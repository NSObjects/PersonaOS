package devicehttp

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// OTAHandler implements the firmware's configuration discovery response.
type OTAHandler struct {
	pairing               *usecase.Pairing
	websocketURL          string
	codeHash              [sha256.Size]byte
	allowLocalWithoutCode bool
	deviceSessionV2       int
}

// NewOTA creates the firmware adapter. A nil pairing policy leaves OTA disabled.
func NewOTA(pairing *usecase.Pairing, websocketURL, code string, allowLocalWithoutCode bool) *OTAHandler {
	return &OTAHandler{
		pairing: pairing, websocketURL: websocketURL, codeHash: sha256.Sum256([]byte(code)),
		allowLocalWithoutCode: allowLocalWithoutCode,
	}
}

// WithDeviceSessionV2 adds the optional integer hint understood by the
// firmware's existing websocket settings parser. Keep the wire key within
// the ESP32 NVS 15-byte key limit. Hello remains authoritative.
func (h *OTAHandler) WithDeviceSessionV2(ready bool) *OTAHandler {
	h.deviceSessionV2 = 0
	if ready {
		h.deviceSessionV2 = 1
	}
	return h
}

// RegisterOTA mounts firmware configuration discovery.
func RegisterOTA(group *echo.Group, h *OTAHandler) {
	group.POST("/device/ota", h.configure)
}

type otaWebSocket struct {
	URL             string `json:"url"`
	Version         int    `json:"version"`
	Token           string `json:"token"`
	DeviceSessionV2 int    `json:"session_v2"`
}

type otaServerTime struct {
	Timestamp int64 `json:"timestamp"`
}

type otaResponse struct {
	WebSocket  otaWebSocket  `json:"websocket"`
	ServerTime otaServerTime `json:"server_time"`
}

func newOTAResponse(ws otaWebSocket) otaResponse {
	// Firmware sets its system clock from this value. A timezone offset
	// would shift the absolute time used for TLS certificate validation.
	return otaResponse{WebSocket: ws, ServerTime: otaServerTime{Timestamp: time.Now().UnixMilli()}}
}

func (h *OTAHandler) configure(c *echo.Context) error {
	c.Response().Header().Set(echo.HeaderCacheControl, cacheControlNoStore)
	if h.pairing == nil {
		return apperr.NewNotFound("device OTA")
	}
	req := c.Request()
	if !h.authorized(req, c.QueryParam("code")) {
		return apperr.NewUnauthorized()
	}
	token, err := h.pairing.Enroll(req.Context(), req.Header.Get(xiaozhi.DeviceIDHeader), req.Header.Get(xiaozhi.ClientIDHeader))
	if err != nil {
		return err
	}
	// The firmware reads websocket at the JSON root without an API envelope.
	return c.JSON(http.StatusOK, newOTAResponse(otaWebSocket{
		URL: h.websocketURL, Version: xiaozhi.Version, Token: token,
		DeviceSessionV2: h.deviceSessionV2,
	}))
}

func (h *OTAHandler) authorized(req *http.Request, code string) bool {
	if !h.allowLocalWithoutCode {
		digest := sha256.Sum256([]byte(code))
		return code != "" && subtle.ConstantTimeCompare(h.codeHash[:], digest[:]) == 1
	}
	// Use the socket peer, never forwarded addressing. Reject browser
	// origins and proxy headers on the code-free firmware endpoint.
	if req.Header.Get("Origin") != "" || req.Header.Get("Forwarded") != "" ||
		req.Header.Get("X-Forwarded-For") != "" || req.Header.Get("X-Real-IP") != "" {
		return false
	}
	peer, err := netip.ParseAddrPort(req.RemoteAddr)
	if err != nil {
		return false
	}
	addr := peer.Addr().Unmap()
	return addr.IsPrivate() || addr.IsLoopback()
}
