// Package devicehttp exposes device provisioning to authorized administrators.
package devicehttp

import (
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
)

// Handler exposes management operations, not device authentication.
type Handler struct {
	uc    *usecase.Usecase
	audit *oprec.Recorder
}

// New constructs the managed device handler.
func New(uc *usecase.Usecase, audit *oprec.Recorder) *Handler {
	return &Handler{uc: uc, audit: audit}
}

// Register mounts device administration routes.
func Register(group *echo.Group, h *Handler) {
	group.GET("/device-instances", h.List)
	group.POST("/device-instances", h.Provision)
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
	err = h.audit.Record(c, "create", "device_instance", strconv.FormatInt(out.Device.ID, 10), "provisioned device", err)
	if err != nil {
		return err
	}
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	return httpresp.Created(c, out)
}

// Revoke disables a device without returning credential material.
func (h *Handler) Revoke(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "device instance")
	if err != nil {
		return err
	}
	err = h.uc.Revoke(c.Request().Context(), id)
	err = h.audit.Record(c, "delete", "device_instance", strconv.FormatInt(id, 10), "revoked device", err)
	if err != nil {
		return err
	}
	return httpresp.OK(c, map[string]int64{"id": id})
}
