package devicehttp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestDeviceVoiceLogTextIsOptInAndBounded(t *testing.T) {
	preview := strings.Repeat("声", voiceLogPreviewRunes)
	for _, tc := range []struct {
		name      string
		enabled   bool
		text      string
		want      string
		truncated bool
	}{
		{name: "disabled", text: "现场语音"},
		{name: "enabled", enabled: true, text: " 现场语音 ", want: "现场语音"},
		{name: "exact limit", enabled: true, text: preview, want: preview},
		{name: "over limit", enabled: true, text: preview + "尾", want: preview, truncated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dst bytes.Buffer
			logger := zerolog.New(&dst)
			session := deviceCaptureSession{logVoiceText: tc.enabled}
			session.voiceLogText(logger.Info(), "transcript_preview", tc.text).Msg("test device voice logging")
			var fields struct {
				Text      *string `json:"transcript_preview"`
				Truncated bool    `json:"transcript_preview_truncated"`
			}
			if err := json.Unmarshal(dst.Bytes(), &fields); err != nil {
				t.Fatalf("JSON log: got %v, want valid JSON", err)
			}
			if got := fields.Text != nil; got != tc.enabled {
				t.Fatalf("text field present: got %t, want %t", got, tc.enabled)
			}
			if fields.Text != nil && *fields.Text != tc.want {
				t.Fatalf("text: got %q, want %q", *fields.Text, tc.want)
			}
			if fields.Truncated != tc.truncated {
				t.Fatalf("truncation: got %t, want %t", fields.Truncated, tc.truncated)
			}
		})
	}
}
