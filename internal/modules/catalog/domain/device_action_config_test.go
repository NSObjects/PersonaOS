package domain

import (
	"errors"
	"testing"
	"time"
)

const (
	testForwardBinding = `{"tool":"self.otto.action","arguments":{"action":"walk","direction":1,"steps":1}}`
	testRaiseBinding   = `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1,"speed":1000}}`
)

func TestDeviceActionConfigValidation(t *testing.T) {
	cfg, err := ParseDeviceActionConfig(testForwardBinding)
	if err != nil || cfg.Tool != "self.otto.action" || len(cfg.Arguments) != 3 {
		t.Fatalf("config=%+v err=%v", cfg, err)
	}
	for _, raw := range []string{
		`{}`,
		`{"tool":"bad name","arguments":{}}`,
		`{"tool":"motion","arguments":null}`,
		`{"tool":"motion","arguments":{"x":null}}`,
		`{"tool":"motion","arguments":{"x":[1]}}`,
		`{"tool":"motion","arguments":{"x":{"a":1}}}`,
		`{"tool":"motion","arguments":{"x":1.5}}`,
		`{"tool":"motion","arguments":{"x":2147483648}}`,
		`{"tool":"motion","arguments":{},"extra":1}`,
		testForwardBinding + "{}",
	} {
		if _, err := ParseDeviceActionConfig(raw); err == nil {
			t.Fatalf("invalid config accepted: %s", raw)
		}
	}
}

func TestDeviceActionBindingSurvivesPublication(t *testing.T) {
	in := publishFixture(t)
	in.Skills[0].Provider = DeviceSkillProvider
	in.Skills[0].Reference = "action:raise_hand"
	in.Skills[0].ToolConfig = testRaiseBinding
	snapshot, err := NewPublishedDeviceConfig(in)
	if err != nil || snapshot.Skills[0].ToolConfig != testRaiseBinding {
		t.Fatalf("publish=%+v err=%v", snapshot, err)
	}
	in.Skills[0].ToolConfig = ""
	if snapshot.Skills[0].ToolConfig != testRaiseBinding {
		t.Fatal("draft modified published binding")
	}
}

func TestDeviceBindingKindIsolation(t *testing.T) {
	for _, reference := range []string{"expression:happy", "storytelling"} {
		resource, err := NewResource(1, ResourceSkill, "test_skill", "Demo", "", "", reference, true, time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if reference == "expression:happy" {
			resource.Provider = DeviceSkillProvider
		}
		if _, err := resource.WithToolConfig(testForwardBinding); err == nil {
			t.Fatalf("unexpected binding accepted for %s", reference)
		}
	}
}

func TestDeviceActionCatalogAndPublicationPolicy(t *testing.T) {
	in := publishFixture(t)
	in.Skills[0].Provider = DeviceSkillProvider
	in.Skills[0].Reference = "action:raise_hand"
	for _, raw := range []string{"", testForwardBinding, testRaiseBinding} {
		resource, err := in.Skills[0].WithToolConfig(raw)
		if (err == nil) != (raw != testForwardBinding) {
			t.Fatalf("catalog binding=%q err=%v", raw, err)
		}
		if err == nil && resource.ToolConfig != raw {
			t.Fatal("catalog changed binding")
		}
		in.Skills[0].ToolConfig = raw
		_, err = NewPublishedDeviceConfig(in)
		if raw == testRaiseBinding {
			if err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, ErrInvalidPublishedConfig) {
			t.Fatalf("invalid publish binding=%q err=%v", raw, err)
		}
	}
}

func TestPublishedDeviceSkillsRejectDuplicateReferences(t *testing.T) {
	in := publishFixture(t)
	in.Skills[0].Provider = DeviceSkillProvider
	in.Skills[0].Reference = testHappyExpression
	other := in.Skills[0]
	other.ID = 7
	other.Code = "skill_b"
	in.Skills = append(in.Skills, other)
	in.Draft.SkillIDs = append(in.Draft.SkillIDs, other.ID)
	if _, err := NewPublishedDeviceConfig(in); !errors.Is(err, ErrInvalidPublishedConfig) {
		t.Fatalf("ambiguous selection published: %v", err)
	}
	// Catalog entries with the same semantics can exist for different device
	// types; distinct references in a single selection remain valid.
	in.Skills[1].Reference = testSadExpression
	if _, err := NewPublishedDeviceConfig(in); err != nil {
		t.Fatal(err)
	}
}
