package devicehttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog/log"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	visionFramePath      = "/device/vision/frame"
	visionSessionHeader  = "X-Device-Session-Id"
	visionRevisionHeader = "X-Vision-Revision"
	visionSequenceHeader = "X-Frame-Sequence"
)

type visionUploadRequest struct {
	credentials xiaozhi.Credentials
	sessionID   string
	revision    uint64
	sequence    uint64
}

func parseVisionUpload(r *http.Request) (visionUploadRequest, int) {
	credentials, err := xiaozhi.ParseDeviceCredentials(r.Header)
	if err != nil || r.Header.Get("Origin") != "" {
		return visionUploadRequest{}, http.StatusUnauthorized
	}
	if r.ContentLength > vision.MaxFrameBytes {
		return visionUploadRequest{}, http.StatusRequestEntityTooLarge
	}
	if r.ContentLength <= 0 || len(r.TransferEncoding) != 0 ||
		r.Header.Get("Content-Type") != "image/jpeg" || r.Header.Get("Content-Encoding") != "" {
		return visionUploadRequest{}, http.StatusBadRequest
	}
	sessionID := r.Header.Get(visionSessionHeader)
	revision, revErr := strconv.ParseUint(r.Header.Get(visionRevisionHeader), 10, 64)
	sequence, seqErr := strconv.ParseUint(r.Header.Get(visionSequenceHeader), 10, 64)
	if sessionID == "" || len(sessionID) > xiaozhi.SessionIDLimit || revErr != nil || seqErr != nil || revision == 0 || sequence == 0 {
		return visionUploadRequest{}, http.StatusBadRequest
	}
	return visionUploadRequest{credentials: credentials, sessionID: sessionID, revision: revision, sequence: sequence}, 0
}

// UploadVisionFrame is a hardware-authenticated, non-cacheable raw JPEG
// endpoint. No administrator cookie, model invocation or disk storage is used.
func (h *SocketHandler) UploadVisionFrame(c *echo.Context) error {
	defer func() {
		if body := c.Request().Body; body != nil {
			if err := body.Close(); err != nil {
				log.Warn().Err(err).Msg("close vision upload request body")
			}
		}
	}()
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	if h == nil || h.authenticate == nil || h.visionConfig == nil {
		return c.NoContent(http.StatusServiceUnavailable)
	}
	if _, err := vision.UploadURL(h.visionURL); err != nil {
		return c.NoContent(http.StatusServiceUnavailable)
	}
	r := c.Request()
	in, status := parseVisionUpload(r)
	if status != 0 {
		return c.NoContent(status)
	}
	return c.NoContent(h.receiveVisionFrame(r, in))
}

func (h *SocketHandler) receiveVisionFrame(r *http.Request, in visionUploadRequest) (status int) {
	ctx := r.Context()
	device, err := h.authenticate(ctx, in.credentials.MAC, in.credentials.Token)
	if err != nil {
		return visionUploadStatus(err)
	}
	defer func() {
		if status >= 400 {
			if camera := h.connections.visionFor(device.ID, in.sessionID); camera != nil {
				camera.frames.RecordRejection(in.revision, status)
			}
		}
	}()
	policy, err := h.authorizeVision(ctx, device, in.revision)
	if err != nil {
		return visionUploadStatus(err)
	}
	upload, release, err := h.connections.reserveVisionUpload(device, in, policy, time.Now())
	if err != nil {
		return visionUploadStatus(err)
	}
	defer release()
	data, err := io.ReadAll(io.LimitReader(r.Body, vision.MaxFrameBytes+1))
	if len(data) > vision.MaxFrameBytes {
		return http.StatusRequestEntityTooLarge
	}
	if err != nil || int64(len(data)) != r.ContentLength {
		return http.StatusBadRequest
	}
	err = upload.CommitGuarded(data, time.Now(), func(commit func() error) error {
		return h.guardVisionCommit(ctx, device, in, commit)
	})
	return visionUploadStatus(err)
}

// guardVisionCommit holds the read side only for the final authority queries
// and short local commit. Managed mutations take the write side before their
// database transaction and release it after invalidating local grants.
func (h *SocketHandler) guardVisionCommit(ctx context.Context, device domain.Instance, in visionUploadRequest, commit func() error) error {
	h.visionAuthority.RLock()
	defer h.visionAuthority.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := h.authenticate(ctx, in.credentials.MAC, in.credentials.Token)
	if err != nil {
		return err
	}
	if current.ID != device.ID || current.DeviceTypeID != device.DeviceTypeID {
		return apperr.NewUnauthorized()
	}
	if _, err := h.authorizeVision(ctx, current, in.revision); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.connections.commitVisionUpload(device, in, commit)
}

func (h *SocketHandler) authorizeVision(ctx context.Context, device domain.Instance, revision uint64) (catalog.VisionConfig, error) {
	snapshot, err := h.visionConfig(ctx, device.DeviceTypeID)
	if err != nil {
		return catalog.VisionConfig{}, err
	}
	if snapshot.DeviceType.ID != device.DeviceTypeID || snapshot.Version <= 0 || uint64(snapshot.Version) != revision {
		return catalog.VisionConfig{}, vision.ErrStale
	}
	policy, err := snapshot.Capabilities.Vision.Normalize()
	if err != nil {
		return catalog.VisionConfig{}, err
	}
	if !snapshot.DeviceType.HasCamera || !policy.Enabled {
		return catalog.VisionConfig{}, vision.ErrDisabled
	}
	return policy, nil
}

func visionUploadStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusNoContent
	case errors.Is(err, vision.ErrStale):
		return http.StatusConflict
	case errors.Is(err, vision.ErrDisabled):
		return http.StatusForbidden
	case errors.Is(err, vision.ErrBusy):
		return http.StatusTooManyRequests
	case errors.Is(err, vision.ErrFrameTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, vision.ErrInvalidJPEG):
		return http.StatusBadRequest
	}
	if app, ok := apperr.Parse(err); ok {
		switch app.Code() {
		case apperr.ErrUnauthorized:
			return http.StatusUnauthorized
		case apperr.ErrForbidden, apperr.ErrNotFound:
			return http.StatusForbidden
		}
	}
	return http.StatusServiceUnavailable
}
