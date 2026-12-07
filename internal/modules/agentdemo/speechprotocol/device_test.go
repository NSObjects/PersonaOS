package speechprotocol

import (
	"slices"
	"strings"
	"testing"
)

const (
	deviceForward = "action:forward"
	deviceWave    = "action:wave"
)

func TestDeviceDecoderAllSplitBoundaries(t *testing.T) {
	raw := "@{action:forward}@{08}你好@{action:wave}呀@@{action:wave}"
	for i := 0; i <= len(raw); i++ {
		d := DeviceDecoder{PreserveSpeech: true}
		var refs []string
		var text strings.Builder
		for _, chunk := range []string{raw[:i], raw[i:]} {
			parts, issues := d.Write(chunk)
			if len(issues) != 0 {
				t.Fatalf("split=%d issues=%v", i, issues)
			}
			for _, part := range parts {
				if part.Reference != "" {
					refs = append(refs, part.Reference)
				} else {
					if len(refs) == 0 {
						t.Fatalf("split=%d text preceded action", i)
					}
					text.WriteString(part.Text)
				}
			}
		}
		if parts, issues := d.Finish(); len(parts)+len(issues) != 0 {
			t.Fatalf("split=%d finish=%v %v", i, parts, issues)
		}
		if !slices.Equal(refs, []string{deviceForward, deviceWave}) || text.String() != "@{08}你好呀@@{action:wave}" {
			t.Fatalf("split=%d refs=%v text=%q", i, refs, text.String())
		}
	}
}

func TestDeviceDecoderPureActionAndMalformed(t *testing.T) {
	var d DeviceDecoder
	if parts, issues := d.Write("@{action:for"); len(parts)+len(issues) != 0 {
		t.Fatalf("partial=%v %v", parts, issues)
	}
	if parts, issues := d.Write("ward}"); len(parts) != 1 || parts[0].Reference != deviceForward || len(issues) != 0 {
		t.Fatalf("complete=%v %v", parts, issues)
	}
	parts, issues := d.Write("@{unknown}@{action:bad!}@{" + strings.Repeat("x", maxDeviceMarker+1))
	if len(parts) != 0 || len(issues) != 3 {
		t.Fatalf("invalid=%v %v", parts, issues)
	}
	parts, issues = d.Write("ignored}正常@{action:wa")
	if len(parts) != 1 || parts[0].Text != "正常" || len(issues) != 0 {
		t.Fatalf("recovered=%v %v", parts, issues)
	}
	if parts, issues = d.Finish(); len(parts) != 0 || !slices.Equal(issues, []Issue{IncompleteCode}) {
		t.Fatalf("finish=%v %v", parts, issues)
	}
}

func TestDeviceDecoderPlainVoice(t *testing.T) {
	var d DeviceDecoder
	parts, issues := d.Write("@{expression:happy}邮箱 demo@example.com @@{action:wave}@{08}")
	var text strings.Builder
	var refs []string
	for _, part := range parts {
		text.WriteString(part.Text)
		if part.Reference != "" {
			refs = append(refs, part.Reference)
		}
	}
	if text.String() != "邮箱 demo@example.com @{action:wave}" || !slices.Equal(refs, []string{"expression:happy"}) || !slices.Equal(issues, []Issue{UnknownCode}) {
		t.Fatalf("plain=%q refs=%v issues=%v", text.String(), refs, issues)
	}
}
