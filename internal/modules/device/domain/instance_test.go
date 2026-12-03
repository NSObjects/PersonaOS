package domain

import (
	"crypto/sha256"
	"errors"
	"testing"
)

func TestDeviceCredential(t *testing.T) {
	token, digest, err := NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	if token == other || digest != sha256.Sum256([]byte(token)) {
		t.Fatal("credential generation failed")
	}
	device := Instance{ID: 1, DeviceTypeID: 42, Enabled: true, TokenHash: digest}
	if got, err := device.Authenticate(token); err != nil || got != 42 {
		t.Fatalf("authentication = %d, %v", got, err)
	}
	for _, invalid := range []string{"", other, token + "x"} {
		if _, err := device.Authenticate(invalid); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("invalid credential accepted: %v", err)
		}
	}
	device.Enabled = false
	if _, err := device.Authenticate(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("disabled device authenticated")
	}
	device.Enabled, device.DeviceTypeID = true, 0
	if _, err := device.Authenticate(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("unbound device authenticated")
	}
}
