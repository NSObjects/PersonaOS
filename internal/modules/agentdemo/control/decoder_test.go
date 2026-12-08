package control

import (
	"slices"
	"strings"
	"testing"
)

const (
	waveCode  = "wave"
	happyCode = "happy"
	waveTag   = "@{action:wave}"
	plainEnds = "前后"
)

func decode(chunks ...string) ([]Event, []Issue) {
	var d Decoder
	var events []Event
	var issues []Issue
	for _, chunk := range chunks {
		out, rejected := d.Write(chunk)
		events = append(events, out...)
		issues = append(issues, rejected...)
	}
	out, rejected := d.Finish()
	return coalesce(append(events, out...)), append(issues, rejected...)
}

func coalesce(events []Event) []Event {
	out := make([]Event, 0, len(events))
	for _, event := range events {
		if event.Kind == Text && len(out) > 0 && out[len(out)-1].Kind == Text {
			out[len(out)-1].Value += event.Value
		} else {
			out = append(out, event)
		}
	}
	return out
}

func TestAllSplitBoundaries(t *testing.T) {
	raw := waveTag + "@{expression:happy}@{sound:laughs}@{voice:happy}你好！demo@example.com @@{action:wave} @@@@ @"
	want := []Event{
		{Kind: Action, Value: waveCode},
		{Kind: Expression, Value: happyCode},
		{Kind: Sound, Value: "laughs"},
		{Kind: Voice, Value: happyCode},
		{Kind: Text, Value: "你好！demo@example.com @{action:wave} @@ @"},
	}
	for i := 0; i <= len(raw); i++ {
		got, issues := decode(raw[:i], raw[i:])
		if !slices.Equal(got, want) || len(issues) != 0 {
			t.Fatalf("split=%d got=%v issues=%v want=%v", i, got, issues, want)
		}
	}
	chunks := make([]string, 0, len(raw))
	for i := range len(raw) {
		chunks = append(chunks, raw[i:i+1])
	}
	got, issues := decode(chunks...)
	if !slices.Equal(got, want) || len(issues) != 0 {
		t.Fatalf("bytewise got=%v issues=%v want=%v", got, issues, want)
	}
}

func TestRejectedMarkerRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		raw    string
		issue  Issue
		remain string
	}{
		{name: "old numeric", raw: "前@{08}后", issue: MalformedMarker, remain: plainEnds},
		{name: "unknown namespace", raw: "前@{light:on}后", issue: UnknownNamespace, remain: plainEnds},
		{name: "invalid code", raw: "前@{action:-wave}后", issue: MalformedMarker, remain: plainEnds},
		{name: "nested introducer", raw: "前@{bad@{action:wave}后", issue: MalformedMarker, remain: plainEnds},
		{name: "oversized", raw: "前@{expression:" + strings.Repeat("a", maxCodeBytes+1) + "}后", issue: MalformedMarker, remain: plainEnds},
		{name: "incomplete", raw: "前@{action:wa", issue: IncompleteMarker, remain: "前"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i <= len(tc.raw); i++ {
				got, issues := decode(tc.raw[:i], tc.raw[i:])
				want := []Event{{Kind: Text, Value: tc.remain}}
				if !slices.Equal(got, want) || !slices.Equal(issues, []Issue{tc.issue}) {
					t.Fatalf("split=%d got=%v issues=%v want=%v %v", i, got, issues, want, tc.issue)
				}
			}
		})
	}
}

func TestCompleteControlIsCandidateImmediately(t *testing.T) {
	var d Decoder
	if got, issues := d.Write("@{action:"); len(got)+len(issues) != 0 {
		t.Fatalf("partial got=%v issues=%v want empty", got, issues)
	}
	want := []Event{{Kind: Action, Value: waveCode}}
	if got, issues := d.Write("wave}"); !slices.Equal(got, want) || len(issues) != 0 {
		t.Fatalf("got=%v issues=%v want=%v", got, issues, want)
	}
	// Syntax does not establish whether a device supports an arbitrary code.
	code := strings.Repeat("x", maxCodeBytes)
	want = []Event{{Kind: Expression, Value: code}}
	if got, issues := d.Write("@{expression:" + code + "}"); !slices.Equal(got, want) || len(issues) != 0 {
		t.Fatalf("got=%v issues=%v want=%v", got, issues, want)
	}
	if got, issues := d.Finish(); len(got)+len(issues) != 0 {
		t.Fatalf("finish got=%v issues=%v want empty", got, issues)
	}
	if got, issues := d.Write(waveTag); len(got)+len(issues) != 0 {
		t.Fatalf("closed got=%v issues=%v want empty", got, issues)
	}
}

func TestOversizedMarkerUsesBoundedState(t *testing.T) {
	var d Decoder
	out, issues := d.Write("@{" + strings.Repeat("x", maxMarkerBytes+1))
	if len(out) != 0 || !slices.Equal(issues, []Issue{MalformedMarker}) || d.prefix != "" || !d.discard {
		t.Fatalf("out=%v issues=%v prefix=%q discard=%t", out, issues, d.prefix, d.discard)
	}
	out, issues = d.Write(strings.Repeat("x", 4096) + "@{action:wave}" + waveTag)
	if !slices.Equal(out, []Event{{Kind: Action, Value: waveCode}}) || len(issues) != 0 {
		t.Fatalf("out=%v issues=%v want one wave after closing brace", out, issues)
	}
}

func FuzzDecoderChunkBoundaries(f *testing.F) {
	for _, seed := range []string{waveTag, "@@{voice:happy}", "@{bad@{action:wave}}", "你好@{voice:happy}呀", "@{" + strings.Repeat("x", maxMarkerBytes+1)} {
		f.Add(seed, uint16(3))
	}
	f.Fuzz(func(t *testing.T, raw string, split uint16) {
		i := int(split) % (len(raw) + 1)
		want, wantIssues := decode(raw)
		got, issues := decode(raw[:i], raw[i:])
		if !slices.Equal(got, want) || !slices.Equal(issues, wantIssues) {
			t.Fatalf("split=%d got=%v %v want=%v %v", i, got, issues, want, wantIssues)
		}
	})
}
