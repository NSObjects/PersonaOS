package configs

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateDeviceOTA(t *testing.T) {
	valid := DeviceOTAConfig{
		DefaultDeviceTypeID: 1,
		WebSocketURL:        "wss://persona.example/api/device/ws",
		PairingCode:         base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("c", 24))),
		CredentialKey:       base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
	}
	for _, tc := range []struct {
		name string
		cfg  DeviceOTAConfig
		want bool
	}{
		{name: "disabled", want: true},
		{name: "configured", cfg: valid, want: true},
		{name: "partial config", cfg: DeviceOTAConfig{DefaultDeviceTypeID: 1}},
		{name: "reject credentials in websocket URL", cfg: DeviceOTAConfig{
			DefaultDeviceTypeID: 1, WebSocketURL: "wss://user:password@persona.example/api/device/ws",
			PairingCode: valid.PairingCode, CredentialKey: valid.CredentialKey,
		}},
		{name: "reject shared secret for both uses", cfg: DeviceOTAConfig{
			DefaultDeviceTypeID: 1, WebSocketURL: valid.WebSocketURL, PairingCode: valid.CredentialKey, CredentialKey: valid.CredentialKey,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDeviceOTA(tc.cfg, SystemConfig{Level: OnlineLevel, Port: ":9322"}); (err == nil) != tc.want {
				t.Fatalf("validation passed: got %t, want %t, error: %v", err == nil, tc.want, err)
			}
		})
	}
}

func TestValidateCodeFreeOTAOnlyOnPrivateDebugListener(t *testing.T) {
	cfg := DeviceOTAConfig{
		DefaultDeviceTypeID:   1,
		WebSocketURL:          "ws://192.168.1.10:19323/api/device/ws",
		CredentialKey:         base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))),
		AllowLocalWithoutCode: true,
	}
	for _, tc := range []struct {
		name   string
		system SystemConfig
		want   bool
	}{
		{name: "private debug", system: SystemConfig{Level: DebugLevel, Port: "192.168.1.10:19323"}, want: true},
		{name: "online", system: SystemConfig{Level: OnlineLevel, Port: "192.168.1.10:19323"}},
		{name: "wildcard listener", system: SystemConfig{Level: DebugLevel, Port: ":19323"}},
		{name: "public address", system: SystemConfig{Level: DebugLevel, Port: "203.0.113.1:19323"}},
		{name: "different publish port", system: SystemConfig{Level: DebugLevel, Port: "192.168.1.10:9322"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDeviceOTA(cfg, tc.system); (err == nil) != tc.want {
				t.Fatalf("validation passed: got %t, want %t, error: %v", err == nil, tc.want, err)
			}
		})
	}
	cfg.AllowLocalWithoutCode = false
	if err := validateDeviceOTA(cfg, SystemConfig{Level: OnlineLevel, Port: ":19323"}); err == nil {
		t.Fatal("online configuration without pairing code: got success, want validation error")
	}
}
