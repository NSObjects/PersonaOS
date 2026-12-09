package usecase

import (
	"encoding/json"
	"testing"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	testMotionRef    = "action:raise_hand"
	testEmotionRef   = "expression:happy"
	testHappyEmotion = "happy"
	testMotionTool   = "self.otto.action"
	testMotionCfg    = `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1,"speed":1000}}`
	testMotionSchema = `{"type":"object","properties":{"action":{"type":"string","default":"sit"},"direction":{"type":"integer","minimum":-1,"maximum":1,"default":1},"speed":{"type":"integer","minimum":100,"maximum":3000,"default":700}}}`
)

func bindingFixture() (catalog.PublishedDeviceConfig, map[string]xiaozhi.MCPTool) {
	p := catalog.PublishedDeviceConfig{
		Capabilities: catalog.DeviceTypeCapabilities{SkillIDs: []int64{1, 2}},
		Skills: []catalog.Resource{
			{ID: 1, Kind: catalog.ResourceSkill, Provider: catalog.DeviceSkillProvider, Enabled: true, Reference: testMotionRef, ToolConfig: testMotionCfg},
			{ID: 2, Kind: catalog.ResourceSkill, Provider: catalog.DeviceSkillProvider, Enabled: true, Reference: testEmotionRef},
		},
	}
	tools := map[string]xiaozhi.MCPTool{testMotionTool: {Name: testMotionTool, InputSchema: json.RawMessage(testMotionSchema)}}
	return p, tools
}

func TestDeviceSkillBindingIntersectsCapabilities(t *testing.T) {
	p, tools := bindingFixture()
	if got := ResolveDeviceSkillBindings(p, nil, nil); len(got) != 0 {
		t.Fatalf("no hardware: %v", got)
	}
	got := ResolveDeviceSkillBindings(p, tools, []string{testHappyEmotion})
	action := got[testMotionRef]
	if len(got) != 2 || action.Tool != testMotionTool || string(action.Arguments) != `{"action":"hands_up","direction":1,"speed":1000}` || got[testEmotionRef].Emotion != testHappyEmotion {
		t.Fatalf("bindings=%+v", got)
	}
	p.Capabilities.SkillIDs = []int64{2}
	if got := ResolveDeviceSkillBindings(p, tools, []string{testHappyEmotion}); len(got) != 1 || got[testEmotionRef].Emotion == "" {
		t.Fatalf("unselected action exposed: %v", got)
	}
}

func TestDeviceSkillBindingRejectsIncompatibleSchema(t *testing.T) {
	for _, schema := range []string{
		`{}`,
		`{"type":"object","properties":{"action":{"type":"string"}}}`,
		`{"type":"object","properties":{"action":{"type":"string"},"direction":{"type":"integer","maximum":0},"speed":{"type":"integer"}}}`,
		`{"type":"object","properties":{"action":{"type":"string","maxLength":2},"direction":{"type":"integer"},"speed":{"type":"integer"}}}`,
		`{"type":"object","properties":{"action":{"type":"string"},"direction":{"type":"integer"},"speed":{"type":"integer"}},"required":["missing"]}`,
		`{"type":"object","properties":{"action":{"type":"string","enum":["sit"]},"direction":{"type":"integer"},"speed":{"type":"integer"}}}`,
	} {
		p, tools := bindingFixture()
		tools[testMotionTool] = xiaozhi.MCPTool{Name: testMotionTool, InputSchema: json.RawMessage(schema)}
		if got := ResolveDeviceSkillBindings(p, tools, nil); len(got) != 0 {
			t.Fatalf("incompatible schema authorized: %s", schema)
		}
	}
}

func TestDeviceSkillBindingRejectsAmbiguousReference(t *testing.T) {
	p, tools := bindingFixture()
	duplicate := p.Skills[0]
	duplicate.ID = 3
	p.Skills = append(p.Skills, duplicate)
	p.Capabilities.SkillIDs = append(p.Capabilities.SkillIDs, duplicate.ID)
	if got := ResolveDeviceSkillBindings(p, tools, nil); len(got) != 0 {
		t.Fatalf("ambiguous reference authorized: %v", got)
	}
	p, tools = bindingFixture()
	p.Skills[0].ToolConfig = ""
	if got := ResolveDeviceSkillBindings(p, tools, nil); len(got) != 0 {
		t.Fatalf("unbound legacy resource authorized: %v", got)
	}
}

func TestLegacyPublishedActionOutsidePolicyRemainsUnavailable(t *testing.T) {
	p, tools := bindingFixture()
	p.Skills[0].ToolConfig = `{"tool":"self.otto.action","arguments":{"action":"walk","direction":1,"speed":1000}}`
	if got := ResolveDeviceSkillBindings(p, tools, []string{testHappyEmotion}); len(got) != 1 || got[testEmotionRef].Emotion == "" {
		t.Fatalf("legacy action escaped runtime policy: %v", got)
	}
}
