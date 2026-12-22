package vision

import (
	"errors"
	"testing"
)

func TestUploadURL(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{input: "wss://persona.example/device/ws", want: "https://persona.example/device/vision/frame"},
		{input: "wss://persona.example:8443/api/v1/device/ws", want: "https://persona.example:8443/api/v1/device/vision/frame"},
		{input: "wss://[::1]:8443/api/device/ws", want: "https://[::1]:8443/api/device/vision/frame"},
		{input: "ws://192.168.1.125:9322/api/device/ws", want: "http://192.168.1.125:9322/api/device/vision/frame"},
		{input: "ws://10.0.0.1/device/ws", want: "http://10.0.0.1/device/vision/frame"},
		{input: "ws://172.16.0.1/device/ws", want: "http://172.16.0.1/device/vision/frame"},
		{input: "ws://172.31.255.254/device/ws", want: "http://172.31.255.254/device/vision/frame"},
		{input: "ws://127.0.0.1/device/ws", want: "http://127.0.0.1/device/vision/frame"},
		{input: "ws://172.15.0.1/device/ws"},
		{input: "ws://172.32.0.1/device/ws"},
		{input: "ws://192.168.1.1.example/device/ws"},
		{input: "ws://10.0.0.1:0/device/ws"},
		{input: "ws://10.0.0.1:65536/device/ws"},
		{input: "ws://10.0.0.1:/device/ws"},
		{input: "ws://10.0.0.1/../device/ws"},
		{input: "ws://10.0.0.1/device/ws?x"},
		{input: "ws://user@10.0.0.1/device/ws"},
		{input: "ws://persona.example/device/ws"},
		{input: "wss://persona.example/device/ws?token=secret"},
		{input: "wss://user:pass@persona.example/device/ws"},
		{input: "wss://persona.example/device/ws#fragment"},
		{input: "wss://persona.example/device%2Fws"},
		{input: "wss://persona.example/other"},
		{input: "wss:///device/ws"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := UploadURL(tc.input)
			if tc.want == "" {
				if !errors.Is(err, ErrInvalidSyncConfig) {
					t.Fatalf("expected invalid URL, got %q, %v", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("URL = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}
