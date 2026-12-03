package devicehttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const publicDeviceWSURL = "wss://voice.example.com/api/device/ws"

func TestConnectionConfigDoesNotIssueCredentials(t *testing.T) {
	h := &SocketHandler{}
	e := echo.New()
	RegisterSocket(e.Group("/api"), h)
	if err := h.WithConnectionURL(publicDeviceWSURL); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api"+deviceConfigPath, strings.NewReader("{}"))
		req.Host = "attacker.example.com"
		req.Header.Set(deviceIDHeader, "aa:bb:cc:00:11:22")
		res := httptest.NewRecorder()
		e.ServeHTTP(res, req)
		var body map[string]map[string]json.RawMessage
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		ws := body["websocket"]
		var address string
		var version int
		if res.Code != http.StatusOK || res.Header().Get(cacheControlHeader) != cacheControlNoStore ||
			len(body) != 1 || len(ws) != 2 || json.Unmarshal(ws["url"], &address) != nil ||
			json.Unmarshal(ws["version"], &version) != nil || address != publicDeviceWSURL || version != xiaozhi.Version {
			t.Fatalf("unexpected connection config: status=%d body=%s", res.Code, res.Body.String())
		}
	}
}

func TestConnectionConfigRejectsUnsafeURL(t *testing.T) {
	h := &SocketHandler{}
	for _, value := range []string{
		"ws://voice.example.com/api/device/ws",
		"wss://token@voice.example.com/api/device/ws",
		publicDeviceWSURL + "?token=secret",
		publicDeviceWSURL + "#secret",
		"wss:///api/device/ws",
		"wss://voice.example.com/wrong",
	} {
		if err := h.WithConnectionURL(value); err == nil {
			t.Fatalf("accepted unsafe URL: %s", value)
		}
	}
	if err := h.WithConnectionURL(""); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	RegisterSocket(e.Group("/api"), h)
	res := httptest.NewRecorder()
	e.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api"+deviceConfigPath, nil))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled discovery returned %d", res.Code)
	}
}
