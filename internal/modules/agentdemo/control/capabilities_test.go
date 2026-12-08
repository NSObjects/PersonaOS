package control

import (
	"slices"
	"strings"
	"testing"
)

const (
	changedCode     = "changed"
	waveDescription = "挥手"
)

func TestSpeechVocabulary(t *testing.T) {
	catalog := SpeechVocabulary()
	counts := map[Kind]int{}
	for _, item := range catalog {
		counts[item.Kind]++
		if !validCode(item.Code) || item.Description == "" {
			t.Fatalf("invalid entry: %v", item)
		}
	}
	if counts[Voice] != 20 || counts[Sound] != 17 || len(NewCapabilities(catalog).Entries()) != len(catalog) {
		t.Fatalf("unexpected vocabulary: %v", counts)
	}
	catalog[0].Code = changedCode
	if SpeechVocabulary()[0].Code == catalog[0].Code {
		t.Fatal("caller mutated vocabulary")
	}
}

func TestCapabilitiesSnapshotAndPrompt(t *testing.T) {
	selected := []Capability{
		{Kind: Expression, Code: happyCode, Description: "开心表情"},
		{Kind: Voice, Code: happyCode, Description: "override"},
		{Kind: Action, Code: waveCode, Description: waveDescription},
		{Kind: Sound, Code: "clears_throat"},
	}
	c := NewCapabilities(selected)
	prompt := c.Instruction()
	for _, entry := range c.Entries() {
		if !c.Allows(Event{Kind: entry.Kind, Value: entry.Code}) || !strings.Contains(prompt, FormatMarker(Event{Kind: entry.Kind, Value: entry.Code})) {
			t.Fatalf("entry absent from authorization or prompt: %v", entry)
		}
	}
	if strings.Contains(prompt, "override") || strings.Contains(prompt, FormatMarker(Event{Kind: Voice, Value: "sad"})) || strings.Contains(prompt, FormatMarker(Event{Kind: Action, Value: "forward"})) {
		t.Fatalf("unexpected prompt: %s", prompt)
	}
	slices.Reverse(selected)
	if NewCapabilities(selected).Instruction() != prompt {
		t.Fatal("prompt order depends on source order")
	}
	selected[0].Code = changedCode
	entries := c.Entries()
	entries[0].Code = changedCode
	if c.Instruction() != prompt || c.Allows(Event{Kind: Action, Value: changedCode}) {
		t.Fatal("mutable snapshot")
	}
}

func TestCapabilitiesRejectAmbiguousOrUnknown(t *testing.T) {
	c := NewCapabilities([]Capability{
		{Kind: Action, Code: waveCode, Description: waveDescription},
		{Kind: Action, Code: waveCode, Description: "another binding"},
		{Kind: Action, Code: "-bad", Description: "invalid"},
		{Kind: Expression, Code: happyCode},
		{Kind: Voice, Code: "invented"},
		{Kind: Text, Code: "literal", Description: "not a control"},
		{Kind: Kind("light"), Code: "on", Description: "unknown namespace"},
	})
	if len(c.Entries()) != 0 || c.HasKind(Action) || c.Instruction() != "" || c.Allows(Event{Kind: Action, Value: waveCode}) {
		t.Fatalf("invalid capability snapshot: %v", c.Entries())
	}
	var empty Capabilities
	if empty.Instruction() != "" || empty.Allows(Event{Kind: Voice, Value: happyCode}) {
		t.Fatal("zero capability snapshot allowed a control")
	}
}

func TestVoiceOnlyCapabilitiesDoNotAdvertiseDeviceCommands(t *testing.T) {
	c := NewCapabilities([]Capability{{Kind: Voice, Code: happyCode}})
	prompt := c.Instruction()
	if !c.HasKind(Voice) || c.HasKind(Sound) || strings.Contains(prompt, "设备控制") || strings.Contains(prompt, "人声事件") {
		t.Fatalf("unexpected voice-only prompt: %s", prompt)
	}
	if c.Allows(Event{Kind: Expression, Value: happyCode}) {
		t.Fatal("voice capability authorized expression")
	}
}
