package configs

import (
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
)

func validateDeviceOTA(cfg DeviceOTAConfig, system SystemConfig) error {
	if cfg == (DeviceOTAConfig{}) {
		return nil
	}
	if cfg.DefaultDeviceTypeID <= 0 {
		return errors.New("device_ota.default_device_type_id must be positive")
	}
	u, err := url.Parse(cfg.WebSocketURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" ||
		u.User != nil || u.Path != "/api/device/ws" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("device_ota.websocket_url must be an absolute ws or wss URL for /api/device/ws")
	}
	if err := validateOTAAccess(cfg, system, u); err != nil {
		return err
	}
	if !validOTASecret(cfg.CredentialKey, 32) || cfg.CredentialKey == cfg.PairingCode {
		return errors.New("device_ota.credential_key must encode 32 to 64 random bytes using unpadded base64url and differ from the pairing code")
	}
	return nil
}

func validateOTAAccess(cfg DeviceOTAConfig, system SystemConfig, ws *url.URL) error {
	if !cfg.AllowLocalWithoutCode || cfg.PairingCode != "" {
		if !validOTASecret(cfg.PairingCode, 16) {
			return errors.New("device_ota.pairing_code must encode 16 to 64 random bytes using unpadded base64url")
		}
	}
	if !cfg.AllowLocalWithoutCode {
		return nil
	}
	// Require a directly reachable, private debug listener. A wildcard,
	// public interface or proxy-facing WebSocket URL cannot enable this mode.
	listen, err := netip.ParseAddrPort(system.Port)
	if err != nil || !isLocalOTAIP(listen.Addr()) || system.Level != DebugLevel || ws.Host != listen.String() {
		return errors.New("device_ota.allow_local_without_code requires debug level, a private or loopback system.port, and the same websocket_url host and port")
	}
	return nil
}

func isLocalOTAIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback()
}

func validOTASecret(raw string, minimum int) bool {
	const maximum = 64
	if len(raw) > base64.RawURLEncoding.EncodedLen(maximum) {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil && len(decoded) >= minimum && base64.RawURLEncoding.EncodeToString(decoded) == raw
}
