package control

import (
	"slices"
	"strings"
	"testing"
)

func TestMarkerRoundTrip(t *testing.T) {
	entries := append(SpeechVocabulary(),
		Capability{Kind: Action, Code: waveCode, Description: "挥手"},
		Capability{Kind: Expression, Code: happyCode, Description: "开心"},
	)
	for _, entry := range entries {
		event := Event{Kind: entry.Kind, Value: entry.Code}
		marker := FormatMarker(event)
		if marker == "" {
			t.Fatalf("missing marker: %v", event)
		}
		for i := range len(marker) + 1 {
			got, issues := decode(marker[:i], marker[i:])
			if !slices.Equal(got, []Event{event}) || len(issues) != 0 {
				t.Fatalf("event=%v split=%d got=%v issues=%v", event, i, got, issues)
			}
		}
	}
	for _, event := range []Event{{Kind: Text, Value: waveCode}, {Kind: Action, Value: "-bad"}, {Kind: Kind("light"), Value: "on"}} {
		if marker := FormatMarker(event); marker != "" {
			t.Fatalf("invalid event formatted: %v %q", event, marker)
		}
	}
}

func TestEscapeTextRoundTrip(t *testing.T) {
	for _, raw := range []string{waveTag, "@@{voice:happy}", "邮箱 demo@example.com @", "@{bad@{action:wave}", "普通文本"} {
		escaped := EscapeText(raw)
		for i := range len(escaped) + 1 {
			got, issues := decode(escaped[:i], escaped[i:])
			if !slices.Equal(got, []Event{{Kind: Text, Value: raw}}) || len(issues) != 0 {
				t.Fatalf("raw=%q split=%d got=%v issues=%v", raw, i, got, issues)
			}
		}
	}
}

func TestPromptAdvertisesExactlyAuthorizedMarkers(t *testing.T) {
	c := NewCapabilities([]Capability{
		{Kind: Action, Code: waveCode, Description: "示例 " + FormatMarker(Event{Kind: Action, Value: "forward"})},
		{Kind: Voice, Code: happyCode},
	})
	// The syntax explanation includes a grammar example; only the generated
	// capability lines are declarations. Descriptions are escaped literal text.
	var declared []Event
	for _, line := range strings.Split(c.Instruction(), "\n") {
		if !strings.HasPrefix(line, markerStart) {
			continue
		}
		events, issues := decode(line)
		if len(issues) != 0 {
			t.Fatalf("invalid declaration %q: %v", line, issues)
		}
		for _, event := range events {
			if event.Kind != Text {
				if !c.Allows(event) {
					t.Fatalf("unauthorized marker in prompt: %v", event)
				}
				declared = append(declared, event)
			}
		}
	}
	want := []Event{{Kind: Action, Value: waveCode}, {Kind: Voice, Value: happyCode}}
	if !slices.Equal(declared, want) {
		t.Fatalf("declared=%v want=%v", declared, want)
	}
}
