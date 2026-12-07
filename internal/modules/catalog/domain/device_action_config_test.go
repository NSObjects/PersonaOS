package domain

import (
	"testing"
	"time"
)

const testForwardBinding = `{"tool":"self.otto.action","arguments":{"action":"walk","direction":1,"steps":1}}`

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
	in.Skills[0].Reference = "action:forward"
	in.Skills[0].ToolConfig = testForwardBinding
	snapshot, err := NewPublishedDeviceConfig(in)
	if err != nil || snapshot.Skills[0].ToolConfig != testForwardBinding {
		t.Fatalf("publish=%+v err=%v", snapshot, err)
	}
	in.Skills[0].ToolConfig = ""
	if snapshot.Skills[0].ToolConfig != testForwardBinding {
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
