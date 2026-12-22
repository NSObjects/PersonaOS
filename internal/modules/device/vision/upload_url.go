package vision

import (
	"net/netip"
	"net/url"
	"strings"
)

// UploadURL derives the camera data-plane endpoint from the trusted
// device WebSocket endpoint. Preserve the deployment path prefix and port.
// Plain uploads require a literal LAN or loopback IPv4 address on both peers.
func UploadURL(websocketURL string) (string, error) {
	u, err := url.Parse(websocketURL)
	if err != nil || u.Hostname() == "" || len(websocketURL) > 512 ||
		strings.ContainsAny(websocketURL, "#%\\ ") || strings.Contains(u.Path, "/../") ||
		u.User != nil || u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		!strings.HasSuffix(u.Path, "/device/ws") {
		return "", ErrInvalidSyncConfig
	}
	switch u.Scheme {
	case "ws":
		if !localEndpoint(u.Host) {
			return "", ErrInvalidSyncConfig
		}
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return "", ErrInvalidSyncConfig
	}
	u.Path = strings.TrimSuffix(u.Path, "/device/ws") + "/device/vision/frame"
	return u.String(), nil
}

// Match the board's literal IPv4 check without resolving a hostname.
func localEndpoint(host string) bool {
	if !strings.Contains(host, ":") {
		host += ":80"
	}

	addr, err := netip.ParseAddrPort(host)
	ip := addr.Addr()
	return err == nil && addr.Port() != 0 && ip.Is4() && (ip.IsPrivate() || ip.IsLoopback())
}
