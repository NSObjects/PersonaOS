package speechprotocol

import (
	"reflect"
	"strings"
	"testing"
)

func decode(chunks ...string) ([]Token, []Issue) {
	var d Decoder
	var tokens []Token
	var issues []Issue
	for _, chunk := range chunks {
		ts, es := d.Write(chunk)
		tokens = append(tokens, ts...)
		issues = append(issues, es...)
	}
	ts, es := d.Finish()
	return append(tokens, ts...), append(issues, es...)
}

// Chunk boundaries may split text tokens but never change their meaning.
func coalesce(tokens []Token) []Token {
	var out []Token
	for _, token := range tokens {
		if token.Kind == Text && len(out) > 0 && out[len(out)-1].Kind == Text {
			out[len(out)-1].Value += token.Value
		} else {
			out = append(out, token)
		}
	}
	return out
}

func TestVocabulary(t *testing.T) {
	if len(directions) != 19 || len(events) != 17 {
		t.Fatal("wrong vocabulary size")
	}
	want := map[string]string{
		"01": "angry", "05": "excited", "08": "happy", "13": "sarcastic",
		"16": "surprised", "17": "tired", "19": "whispering",
		"20": "chuckles", "21": "clears throat", "28": "laughs", "31": "sighs", "36": "yawns",
	}
	for code, name := range want {
		tokens, issues := decode("@{" + code + "}好")
		if len(issues) != 0 || len(tokens) < 2 || tokens[0].Value != name {
			t.Fatalf("%s: %#v %#v", code, tokens, issues)
		}
	}
}

func TestChunkBoundaries(t *testing.T) {
	raw := "@{19}嘘。@{16}是你！@{28} demo@example.com 数组[0] @@{08} @@@@"
	want := []Token{
		{Direction, "whispering"},
		{Text, "嘘。"},
		{Direction, "surprised"},
		{Text, "是你！"},
		{Event, "laughs"},
		{Text, " demo@example.com 数组[0] @{08} @@"},
	}
	for i := 0; i <= len(raw); i++ {
		tokens, issues := decode(raw[:i], raw[i:])
		if len(issues) != 0 || !reflect.DeepEqual(coalesce(tokens), want) {
			t.Fatalf("split %d: %#v %#v", i, tokens, issues)
		}
	}
	chunks := make([]string, 0, len(raw))
	for _, r := range raw {
		chunks = append(chunks, string(r))
	}
	tokens, issues := decode(chunks...)
	if len(issues) != 0 || !reflect.DeepEqual(coalesce(tokens), want) {
		t.Fatalf("rune split: %#v %#v", tokens, issues)
	}
}

func TestLiteralText(t *testing.T) {
	for raw, want := range map[string]string{
		"demo@example.com": "demo@example.com", "数组[0]": "数组[0]",
		"[happy]": "[happy]", "@123456": "@123456", "@@{08}": "@{08}",
		"@@@@": "@@", "@": "@", "普通文本": "普通文本",
	} {
		tokens, issues := decode(raw)
		if len(issues) != 0 || Plain(tokens) != want {
			t.Fatalf("%q: %#v %#v", raw, tokens, issues)
		}
		for _, token := range tokens {
			if token.Kind != Text {
				t.Fatalf("literal became a control: %#v", token)
			}
		}
	}
}

func TestRecover(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		plain string
		issue Issue
	}{
		{"前@{99}后", "前后", UnknownCode},
		{"前@{8}后", "前后", MalformedCode},
		{"前@{08", "前", IncompleteCode},
		{"前@{08}", "前", TrailingDirection},
		{"@{08}@{05}好", "好", AdjacentDirection},
		{"@{08}好@{00}继续", "好继续", UnsupportedReset},
	} {
		tokens, issues := decode(tc.raw)
		if !reflect.DeepEqual(issues, []Issue{tc.issue}) || Plain(tokens) != tc.plain {
			t.Fatalf("%q: %#v %#v", tc.raw, tokens, issues)
		}
	}
}

func TestDirectionWaitsForSpeech(t *testing.T) {
	var d Decoder
	tokens, issues := d.Write("@{08}")
	if len(tokens) != 0 || len(issues) != 0 {
		t.Fatalf("premature control: %#v %#v", tokens, issues)
	}
	tokens, issues = d.Write("  @{31}")
	if len(tokens) != 0 || len(issues) != 0 {
		t.Fatalf("premature control: %#v %#v", tokens, issues)
	}
	tokens, issues = d.Finish()
	if !reflect.DeepEqual(tokens, []Token{{Text, "  "}, {Event, "sighs"}}) || !reflect.DeepEqual(issues, []Issue{TrailingDirection}) {
		t.Fatalf("finish: %#v %#v", tokens, issues)
	}
}

func TestPendingBound(t *testing.T) {
	tokens, issues := decode("@{08}", strings.Repeat(" ", maxPending+1), "正文")
	if Plain(tokens) != strings.Repeat(" ", maxPending+1)+"正文" || !reflect.DeepEqual(issues, []Issue{PendingLimit}) {
		t.Fatalf("pending bound: %#v %#v", tokens, issues)
	}
}
