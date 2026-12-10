// Package devicehttp exposes device provisioning to authorized administrators.
package devicehttp

import (
	"context"
	"strconv"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/audit/oprec"
	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

const (
	cacheControlHeader  = "Cache-Control"
	cacheControlNoStore = "no-store"
	deviceResource      = "device_instance"
	deviceInstanceLabel = "device instance"
)

// Handler exposes management operations, not device authentication.
type Handler struct {
	uc            *usecase.Usecase
	audit         *oprec.Recorder
	disconnect    func(int64)
	traces        func(int64) []DeviceTrace
	lockAuthority func() func()
	visionRead    func(context.Context, int64, bool) (VisionStatus, []byte, error)
}

// New constructs the managed device handler.
func New(uc *usecase.Usecase, audit *oprec.Recorder) *Handler {
	return &Handler{uc: uc, audit: audit}
}

// WithDisconnect connects successful revocation to the local socket lifecycle.
func (h *Handler) WithDisconnect(disconnect func(int64)) *Handler {
	h.disconnect = disconnect
	return h
}

// WithAuthorityLock serializes managed credential changes with vision commits.
func (h *Handler) WithAuthorityLock(lock func() func()) *Handler {
	h.lockAuthority = lock
	return h
}

// WithTraces connects the administrator read endpoint to recent device diagnostics.
func (h *Handler) WithTraces(traces func(int64) []DeviceTrace) *Handler {
	h.traces = traces
	return h
}

// WithVisionRead connects managed status and preview to the device runtime.
func (h *Handler) WithVisionRead(read func(context.Context, int64, bool) (VisionStatus, []byte, error)) *Handler {
	h.visionRead = read
	return h
}

// Register mounts device administration routes.
func Register(group *echo.Group, h *Handler) {
	group.GET("/device-instances", h.List)
	group.GET("/device-instances/:id/traces", h.Traces)
	group.GET("/device-instances/:id/vision/status", h.VisionStatus)
	group.GET("/device-instances/:id/vision/frame", h.VisionFrame)
	group.POST("/device-instances", h.Provision)
	group.POST("/device-instances/:id/reissue", h.Reissue)
	group.DELETE("/device-instances/:id", h.Revoke)
}

// List returns device metadata, never credentials.
func (h *Handler) List(c *echo.Context) error {
	devices, err := h.uc.List(c.Request().Context())
	if err != nil {
		return err
	}
	return httpresp.OK(c, devices)
}

// Traces returns bounded, redacted completed diagnostics, never device credentials.
func (h *Handler) Traces(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", deviceInstanceLabel)
	if err != nil {
		return err
	}
	traces := []DeviceTrace{}
	if h.traces != nil {
		traces = h.traces(id)
	}
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	return httpresp.OK(c, traces)
}

// Provision creates a bound device and returns its credential once.
func (h *Handler) Provision(c *echo.Context) error {
	var in struct {
		DeviceTypeID int64  `json:"device_type_id"`
		MAC          string `json:"mac"`
	}
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	out, err := h.uc.Provision(c.Request().Context(), in.DeviceTypeID, in.MAC)
	err = h.audit.Record(c, "create", deviceResource, strconv.FormatInt(out.Device.ID, 10), "provisioned device", err)
	if err != nil {
		return err
	}
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	return httpresp.Created(c, out)
}

// Reissue replaces the binding and token of a stopped device.
func (h *Handler) Reissue(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", deviceInstanceLabel)
	if err != nil {
		return err
	}
	var in struct {
		DeviceTypeID int64 `json:"device_type_id"`
	}
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	out, err := h.reissue(c.Request().Context(), id, in.DeviceTypeID)
	err = h.audit.Record(c, "create", deviceResource, strconv.FormatInt(id, 10), "reissued device credential", err)
	if err != nil {
		return err
	}
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	return httpresp.OK(c, out)
}

// Revoke disables a device without returning credential material.
func (h *Handler) Revoke(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", deviceInstanceLabel)
	if err != nil {
		return err
	}
	err = h.revoke(c.Request().Context(), id)
	err = h.audit.Record(c, "delete", deviceResource, strconv.FormatInt(id, 10), "revoked device", err)
	if err != nil {
		return err
	}
	return httpresp.OK(c, map[string]int64{"id": id})
}

func (h *Handler) reissue(ctx context.Context, id, typeID int64) (usecase.Provisioned, error) {
	if h.lockAuthority != nil {
		unlock := h.lockAuthority()
		defer unlock()
	}
	return h.uc.Reissue(ctx, id, typeID)
}

func (h *Handler) revoke(ctx context.Context, id int64) error {
	if h.lockAuthority != nil {
		unlock := h.lockAuthority()
		defer unlock()
	}
	err := h.uc.Revoke(ctx, id)
	if err == nil && h.disconnect != nil {
		h.disconnect(id)
	}
	return err
}
