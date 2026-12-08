package speech

import (
	"slices"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
)

const (
	happy  = "happy"
	laughs = "laughs"
	line   = "你好"
)

func TestEncoderPreservesDirectionAndIndependentSounds(t *testing.T) {
	var e Encoder
	for _, event := range []control.Event{
		{Kind: control.Voice, Value: happy},
		{Kind: control.Text, Value: " "},
		{Kind: control.Sound, Value: laughs},
	} {
		if got, issue := e.Write(event); got != "" || issue != "" {
			t.Fatalf("premature event=%v got=%q issue=%s", event, got, issue)
		}
	}
	if got, issue := e.Write(control.Event{Kind: control.Text, Value: line}); got != "[happy] [laughs]你好" || issue != "" {
		t.Fatalf("got=%q issue=%s", got, issue)
	}
	if got, issue := e.FinishMessage(); got != "" || issue != "" {
		t.Fatalf("finish got=%q issue=%s", got, issue)
	}
	if got, issue := e.Write(control.Event{Kind: control.Voice, Value: naturalCode}); got != "" || issue != UnsupportedReset {
		t.Fatalf("reset got=%q issue=%s", got, issue)
	}
}

func TestEncoderDropsOrphanDirectionAtMessageBoundary(t *testing.T) {
	var e Encoder
	for _, event := range []control.Event{
		{Kind: control.Voice, Value: happy},
		{Kind: control.Sound, Value: "clears_throat"},
	} {
		if got, issue := e.Write(event); got != "" || issue != "" {
			t.Fatalf("got=%q issue=%s", got, issue)
		}
	}
	if got, issue := e.FinishMessage(); got != "[clears throat]" || issue != TrailingDirection {
		t.Fatalf("finish got=%q issue=%s", got, issue)
	}
	if got, issue := e.Write(control.Event{Kind: control.Text, Value: line}); got != line || issue != "" {
		t.Fatalf("next message got=%q issue=%s", got, issue)
	}
}

func TestEncoderRetainsFirstDirectionAndBoundsPending(t *testing.T) {
	var e Encoder
	if got, issue := e.Write(control.Event{Kind: control.Voice, Value: happy}); got != "" || issue != "" {
		t.Fatalf("got=%q issue=%s", got, issue)
	}
	if got, issue := e.Write(control.Event{Kind: control.Voice, Value: "excited"}); got != "" || issue != AdjacentDirection {
		t.Fatalf("adjacent got=%q issue=%s", got, issue)
	}
	space := strings.Repeat(" ", maxPending+1)
	if got, issue := e.Write(control.Event{Kind: control.Text, Value: space}); got != space || issue != PendingLimit {
		t.Fatalf("bound got=%q issue=%s", got, issue)
	}
	if got, issue := e.Write(control.Event{Kind: control.Text, Value: line}); got != line || issue != "" {
		t.Fatalf("got=%q issue=%s", got, issue)
	}
}

func TestEncoderMapsAllSpeechVocabulary(t *testing.T) {
	// Independent frozen native tag fixtures from the previously validated
	// numeric protocol; do not derive expected tags from semantic spelling.
	wantDirections := strings.Fields("angry crying desperate disgusted excited fearful frustrated happy muttering nervous panicked sad sarcastic shouting stammering surprised tired trembling whispering")
	wantSounds := strings.Split("chuckles|clears throat|coughs|exhales sharply|gasps|giggles|groans|inhales deeply|laughs|pants|scoffs|sighs|sneezes|sniffs|sobs|wheezing|yawns", "|")
	entries := SeedCapabilities().Entries()
	if len(entries) != len(wantDirections)+len(wantSounds)+1 {
		t.Fatalf("unexpected Seed mapping count: %d", len(entries))
	}
	gotTags := map[control.Kind][]string{}
	for _, entry := range entries {
		var e Encoder
		event := control.Event{Kind: entry.Kind, Value: entry.Code}
		first, firstIssue := e.Write(event)
		text, textIssue := e.Write(control.Event{Kind: control.Text, Value: line})
		last, lastIssue := e.FinishMessage()
		combined := first + text + last
		tag, ok := strings.CutSuffix(combined, line)
		if !ok || firstIssue != "" || textIssue != "" || lastIssue != "" {
			t.Fatalf("entry=%v got=%q issues=%v", entry, combined, []Issue{firstIssue, textIssue, lastIssue})
		}
		if entry.Kind == control.Voice && entry.Code == naturalCode {
			if tag != "" {
				t.Fatalf("initial natural emitted native tag: %q", tag)
			}
			continue
		}
		if tag != "["+strings.ReplaceAll(entry.Code, "_", " ")+"]" {
			t.Fatalf("wrong association for %v: %q", entry, tag)
		}
		gotTags[entry.Kind] = append(gotTags[entry.Kind], tag)
	}
	assertNativeTags(t, gotTags[control.Voice], wantDirections)
	assertNativeTags(t, gotTags[control.Sound], wantSounds)
}

func assertNativeTags(t *testing.T, got, names []string) {
	t.Helper()
	want := make([]string, 0, len(names))
	for _, name := range names {
		want = append(want, "["+name+"]")
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("native tags got=%v want=%v", got, want)
	}
}

func TestEncoderNeverReparsesLiteralControls(t *testing.T) {
	var e Encoder
	raw := "[happy] " + control.FormatMarker(control.Event{Kind: control.Action, Value: "wave"})
	got, issue := e.Write(control.Event{Kind: control.Text, Value: raw})
	if got != LiteralText(raw) || issue != "" {
		t.Fatalf("got=%q issue=%s", got, issue)
	}
	for _, kind := range []control.Kind{control.Action, control.Expression, control.Sound} {
		got, issue := e.Write(control.Event{Kind: kind, Value: happy})
		if got != "" || issue != UnsupportedEvent {
			t.Fatalf("kind=%s got=%q issue=%s", kind, got, issue)
		}
	}
}

func TestEncoderBoundedSoundQueue(t *testing.T) {
	var e Encoder
	e.Write(control.Event{Kind: control.Voice, Value: happy})
	var issues []Issue
	var out strings.Builder
	for range maxPending {
		text, issue := e.Write(control.Event{Kind: control.Sound, Value: laughs})
		out.WriteString(text)
		if issue != "" {
			issues = append(issues, issue)
		}
	}
	if !slices.Equal(issues, []Issue{PendingLimit}) || out.String() != strings.Repeat("[laughs]", maxPending) {
		t.Fatalf("output bytes=%d issues=%v", out.Len(), issues)
	}
}
