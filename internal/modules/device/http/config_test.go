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

func TestConnectionConfigPreservesProvisionedAddressAndCredentials(t *testing.T) {
	h := &SocketHandler{}
	e := echo.New()
	RegisterSocket(e.Group("/api"), h)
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
		var version int
		if res.Code != http.StatusOK || res.Header().Get(cacheControlHeader) != cacheControlNoStore ||
			len(body) != 1 || len(ws) != 1 ||
			json.Unmarshal(ws["version"], &version) != nil || version != xiaozhi.Version {
			t.Fatalf("unexpected connection config: status=%d body=%s", res.Code, res.Body.String())
		}
	}
}
