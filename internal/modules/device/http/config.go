package devicehttp

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	deviceConfigPath    = "/device/config"
	deviceWSPath        = "/device/ws"
	cacheControlHeader  = "Cache-Control"
	cacheControlNoStore = "no-store"
)

// ConnectionConfig selects WebSocket for firmware startup without overwriting
// the address or credential already provisioned in the device's NVS.
func (h *SocketHandler) ConnectionConfig(c *echo.Context) error {
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	return c.JSON(http.StatusOK, map[string]any{
		"websocket": map[string]int{"version": xiaozhi.Version},
	})
}
