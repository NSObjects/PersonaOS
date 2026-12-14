package devicehttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

// VisionStatus is a local runtime observation, not a persisted camera setting.
// It never exposes a credential, upload URL, raw ACK reason or image bytes.
type VisionStatus struct {
	Online     bool               `json:"online"`
	Negotiated bool               `json:"negotiated"`
	Enabled    bool               `json:"enabled"`
	Revision   uint64             `json:"revision"`
	IntervalMS int                `json:"interval_ms,omitempty"`
	Delivery   vision.SyncStatus  `json:"delivery"`
	Attempts   int                `json:"attempts"`
	Frame      vision.FrameStatus `json:"frame"`
}

type visionReadLease struct {
	id     string
	typeID int64
	camera *visionLink
}

func (r *connectionRegistry) visionReadLease(id int64) visionReadLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.active[id]
	if l == nil || l.retired || l.ctx.Err() != nil {
		return visionReadLease{}
	}
	return visionReadLease{id: l.sessionID, typeID: l.deviceTypeID, camera: l.vision}
}

// ReadVision takes the same authority read gate as image commits. Managed
// mutation cannot cross the credential/config checks and local frame copy.
// A disconnected or unknown instance has no local online runtime.
func (h *SocketHandler) ReadVision(ctx context.Context, id int64, withFrame bool) (VisionStatus, []byte, error) {
	return h.readVision(ctx, id, "", 0, withFrame)
}

func (h *SocketHandler) readVision(ctx context.Context, id int64, session string, revision uint64, withFrame bool) (VisionStatus, []byte, error) {
	h.visionAuthority.RLock()
	defer h.visionAuthority.RUnlock()
	lease := h.connections.visionReadLease(id)
	if session != "" && lease.id != session {
		return VisionStatus{}, nil, vision.ErrStale
	}
	status := VisionStatus{
		Online: lease.id != "", Negotiated: lease.camera != nil,
		Delivery: vision.SyncUnconfigured,
	}
	if lease.camera == nil {
		return status, nil, nil
	}
	if lease.camera.authorize == nil || h.visionConfig == nil {
		return VisionStatus{}, nil, apperr.NewUnauthorized()
	}
	if err := lease.camera.authorize(ctx); err != nil {
		return VisionStatus{}, nil, err
	}
	snapshot, err := h.visionConfig(ctx, lease.typeID)
	if err != nil {
		return VisionStatus{}, nil, err
	}
	if snapshot.DeviceType.ID != lease.typeID || snapshot.Version <= 0 {
		return VisionStatus{}, nil, vision.ErrStale
	}
	policy, err := snapshot.Capabilities.Vision.Normalize()
	if err != nil {
		return VisionStatus{}, nil, err
	}
	status.Enabled = policy.Enabled && snapshot.DeviceType.HasCamera
	status.Revision = uint64(snapshot.Version)
	if revision != 0 && revision != status.Revision {
		return VisionStatus{}, nil, vision.ErrStale
	}
	status.IntervalMS = policy.EffectiveIntervalMS()
	return h.connections.readVisionSnapshot(id, lease, status, withFrame)
}

func (r *connectionRegistry) readVisionSnapshot(id int64, expected visionReadLease, status VisionStatus, withFrame bool) (VisionStatus, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.active[id]
	if l == nil || l.retired || l.ctx.Err() != nil || l.sessionID != expected.id ||
		l.deviceTypeID != expected.typeID || l.vision != expected.camera {
		return VisionStatus{Delivery: vision.SyncUnconfigured}, nil, nil
	}
	camera := l.vision
	delivery := camera.sync.Snapshot()
	if delivery.Config.Revision != status.Revision {
		return status, nil, nil // DB changed before local notification; fail closed.
	}
	status.Delivery = delivery.Status
	status.Attempts = delivery.Attempts
	if !status.Enabled {
		return status, nil, nil
	}
	now := time.Now()
	frameStatus, err := camera.frames.Inspect(expected.id, status.Revision, now)
	if err != nil {
		status.Delivery = vision.SyncUnconfigured
		return status, nil, nil
	}
	status.Frame = frameStatus
	if !withFrame || !frameStatus.Fresh {
		return status, nil, nil
	}
	frame, err := camera.frames.Latest(expected.id, status.Revision, now)
	if errors.Is(err, vision.ErrNoFrame) || errors.Is(err, vision.ErrStale) || errors.Is(err, vision.ErrDisabled) {
		status.Frame = vision.FrameStatus{}
		return status, nil, nil
	}
	return status, frame.JPEG, err
}

// VisionStatus returns metadata for a local device runtime, even if offline.
func (h *Handler) VisionStatus(c *echo.Context) error {
	status, _, err := h.readManagedVision(c, false)
	if err != nil {
		return err
	}
	return httpresp.OK(c, status)
}

// VisionFrame returns only a fresh authorized image, not historical data.
func (h *Handler) VisionFrame(c *echo.Context) error {
	_, jpeg, err := h.readManagedVision(c, true)
	if err != nil {
		return err
	}
	if len(jpeg) == 0 {
		return c.NoContent(http.StatusNotFound)
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return c.Blob(http.StatusOK, "image/jpeg", jpeg)
}

func (h *Handler) readManagedVision(c *echo.Context, withFrame bool) (VisionStatus, []byte, error) {
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	id, err := httpreq.PathID(c, "id", deviceInstanceLabel)
	if err != nil {
		return VisionStatus{}, nil, err
	}
	if h.visionRead == nil {
		return VisionStatus{Delivery: vision.SyncUnconfigured}, nil, nil
	}
	return h.visionRead(c.Request().Context(), id, withFrame)
}
