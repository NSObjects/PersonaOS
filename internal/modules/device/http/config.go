package devicehttp

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	deviceConfigPath    = "/device/config"
	deviceWSPath        = "/device/ws"
	cacheControlHeader  = "Cache-Control"
	cacheControlNoStore = "no-store"
)

type connectionConfig struct {
	URL     string `json:"url"`
	Version int    `json:"version"`
}

// WithConnectionURL sets the server-owned public WebSocket address. An empty
// value disables discovery without preventing the rest of PersonaOS starting.
func (h *SocketHandler) WithConnectionURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		h.connectionURL = ""
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil ||
		u.Path != "/api"+deviceWSPath || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("invalid PERSONAOS_DEVICE_WS_URL: expected wss://host/api/device/ws without credentials or query")
	}
	h.connectionURL = u.String()
	return nil
}

// ConnectionConfig is the firmware's OTA configuration response, not a
// credential issuer. Omitted token preserves the physically provisioned NVS
// websocket.token; omitted mqtt selects WebSocket on the existing firmware.
func (h *SocketHandler) ConnectionConfig(c *echo.Context) error {
	c.Response().Header().Set(cacheControlHeader, cacheControlNoStore)
	if h.connectionURL == "" {
		return c.NoContent(http.StatusServiceUnavailable)
	}
	return c.JSON(http.StatusOK, struct {
		WebSocket connectionConfig `json:"websocket"`
	}{WebSocket: connectionConfig{URL: h.connectionURL, Version: xiaozhi.Version}})
}
