package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const profileTestIdentity = "一个守灯人"

func characterProfileFixture() CharacterProfile {
	return CharacterProfile{
		SchemaVersion: CharacterProfileSchemaVersion,
		Identity:      profileTestIdentity,
		Personality:   "耐心",
		Greetings:     []string{"你好"},
		Examples: []DialogueExample{{
			ID: "greeting", Enabled: true, Priority: 10,
			Messages: []ExampleMessage{
				{Role: exampleRoleUser, Content: "今天有点累"},
				{Role: exampleRoleAssistant, Content: "先休息一会儿"},
			},
		}},
	}
}

func TestCharacterProfileRoundTrip(t *testing.T) {
	want := characterProfileFixture()
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCharacterProfile(string(raw))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
}

func TestCharacterProfileRejectsInvalidJSON(t *testing.T) {
	for _, raw := range []string{
		"",
		"null",
		`{"schema_version":2,"identity":"a"}`,
		`{"schema_version":1,"identity":"a","unknown":true}`,
		`{"schema_version":1,"identity":"a"} {}`,
		`{"schema_version":1,"identity":"a","examples":[{"id":"ab","unexpected":1}]}`,
		"{\"schema_version\":1,\"identity\":\"\xff\"}",
		strings.Repeat(" ", MaxCharacterProfileBytes+1),
	} {
		if _, err := ParseCharacterProfile(raw); !errors.Is(err, ErrInvalidCharacterProfile) {
			t.Fatalf("invalid JSON accepted: length=%d, error=%v", len(raw), err)
		}
	}
}

func TestCharacterProfileBounds(t *testing.T) {
	p := CharacterProfile{SchemaVersion: CharacterProfileSchemaVersion, Identity: strings.Repeat("字", MaxCharacterIdentityRunes)}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Behavior = "字"
	if err := p.Validate(); !errors.Is(err, ErrInvalidCharacterProfile) {
		t.Fatalf("combined identity budget error = %v", err)
	}
}

func TestCharacterProfileRejectsInvalidExamples(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*CharacterProfile)
	}{
		{"missing identity", func(p *CharacterProfile) { p.Identity = " " }},
		{"invalid utf8", func(p *CharacterProfile) { p.Personality = "\xff" }},
		{"long scenario", func(p *CharacterProfile) { p.Scenario = strings.Repeat("a", MaxCharacterScenarioRunes+1) }},
		{"blank greeting", func(p *CharacterProfile) { p.Greetings[0] = " " }},
		{"duplicate example", func(p *CharacterProfile) { p.Examples = append(p.Examples, p.Examples[0]) }},
		{"incomplete dialog", func(p *CharacterProfile) { p.Examples[0].Messages = p.Examples[0].Messages[:1] }},
		{"invalid role", func(p *CharacterProfile) { p.Examples[0].Messages[0].Role = "system" }},
		{"invalid order", func(p *CharacterProfile) { p.Examples[0].Messages[0].Role = exampleRoleAssistant }},
		{"empty message", func(p *CharacterProfile) { p.Examples[0].Messages[0].Content = "" }},
		{"invalid priority", func(p *CharacterProfile) { p.Examples[0].Priority = -1 }},
		{"oversized example", func(p *CharacterProfile) {
			p.Examples[0].Messages[0].Content = strings.Repeat("字", MaxCharacterExampleRunes)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := characterProfileFixture()
			tc.mutate(&p)
			if err := p.Validate(); !errors.Is(err, ErrInvalidCharacterProfile) {
				t.Fatalf("invalid profile accepted: %v", err)
			}
		})
	}
}

func TestCharacterProfileClone(t *testing.T) {
	p := characterProfileFixture()
	clone := p.Clone()
	clone.Identity = "changed"
	clone.Greetings[0] = ""
	clone.Examples[0].Messages[0].Content = ""
	clone.Examples[0].Enabled = false
	if !reflect.DeepEqual(p, characterProfileFixture()) {
		t.Fatal("clone mutated original profile")
	}
}

func TestContextualExampleKeywords(t *testing.T) {
	p := characterProfileFixture()
	p.ExampleSelection = ExampleSelectionContextual
	if err := p.Validate(); !errors.Is(err, ErrInvalidCharacterProfile) {
		t.Fatalf("missing keywords accepted: %v", err)
	}
	p.Examples[0].Keywords = []string{"游戏", "Win"}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	clone := p.Clone()
	clone.Examples[0].Keywords[0] = "changed"
	if p.Examples[0].Keywords[0] != "游戏" {
		t.Fatal("keyword slice aliased")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCharacterProfile(string(raw))
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("round trip: %v", err)
	}
	for _, words := range [][]string{{" "}, {"Win", " win "}, {strings.Repeat("字", 33)}, {"a", "b", "c", "d", "e", "f", "g", "h", "i"}} {
		p.Examples[0].Keywords = words
		if err := p.Validate(); !errors.Is(err, ErrInvalidCharacterProfile) {
			t.Fatalf("invalid keywords accepted: %v", words)
		}
	}
	p.Examples[0].Keywords = nil
	p.Examples[0].Enabled = false
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.ExampleSelection = "bad"
	if err := p.Validate(); !errors.Is(err, ErrInvalidCharacterProfile) {
		t.Fatalf("unknown mode accepted: %v", err)
	}
}
