package vision

import (
	"net/url"
	"strings"
)

// UploadURL derives the camera data-plane endpoint from the trusted public
// device WebSocket endpoint. Preserve the deployment path prefix and port.
// Plain WS is not sufficient to authorize a credential-bearing JPEG upload.
func UploadURL(websocketURL string) (string, error) {
	u, err := url.Parse(websocketURL)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" ||
		u.User != nil || u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		!strings.HasSuffix(u.Path, "/device/ws") {
		return "", ErrInvalidSyncConfig
	}
	u.Scheme = "https"
	u.Path = strings.TrimSuffix(u.Path, "/device/ws") + "/device/vision/frame"
	return u.String(), nil
}
