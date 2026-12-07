package domain

import (
	"errors"
	"testing"
	"time"
)

const (
	testHappyExpression        = "expression:happy"
	testInvalidDeviceReference = "system:reboot"
)

func TestDeviceSkillReferences(t *testing.T) {
	for _, reference := range []string{"action:221", testHappyExpression, "expression:310"} {
		resource, err := NewResource(1, ResourceSkill, "demo_skill", "Demo", "", DeviceSkillProvider, reference, true, time.Time{}, time.Time{})
		if err != nil || resource.Reference != reference {
			t.Fatalf("reference %q: got %+v, %v; want valid resource", reference, resource, err)
		}
	}
	for _, reference := range []string{"storytelling", "action:", "action:../../wave", "expression:happy extra", testInvalidDeviceReference, "action:WAVE"} {
		_, err := NewResource(1, ResourceSkill, "demo_skill", "Demo", "", DeviceSkillProvider, reference, true, time.Time{}, time.Time{})
		if !errors.Is(err, ErrInvalidResource) {
			t.Fatalf("reference %q: got %v, want invalid resource", reference, err)
		}
	}
}

func TestAuthorizedDeviceSkillsRequirePublishedSelectionAndHardware(t *testing.T) {
	in := publishFixture(t)
	in.Skills[0].Provider = DeviceSkillProvider
	in.Skills[0].Reference = testHappyExpression
	published, err := NewPublishedDeviceConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, supported := range [][]string{nil, {"expression:sad"}, {"action:happy"}} {
		if got := published.AuthorizedDeviceSkills(supported); len(got) != 0 {
			t.Fatalf("hardware %v: got %v, want no commands", supported, got)
		}
	}
	supported := []string{testHappyExpression, "action:221"}
	got := published.AuthorizedDeviceSkills(supported)
	if len(got) != 1 || got[0].ID != in.Skills[0].ID {
		t.Fatalf("authorized = %v, want only the applied expression", got)
	}
	got[0].Reference = "expression:sad"
	if published.Skills[0].Reference != testHappyExpression {
		t.Fatal("authorization result mutated the applied snapshot")
	}
	published.Capabilities.SkillIDs = nil
	if got := published.AuthorizedDeviceSkills(supported); len(got) != 0 {
		t.Fatalf("unselected resource authorized: %v", got)
	}
}

func TestDeviceSkillDoesNotAuthorizeOtherResourceKinds(t *testing.T) {
	const reference = "action:221"
	for _, resource := range []Resource{
		{ID: 1, Kind: ResourceSkill, Provider: DeviceSkillProvider, Reference: reference},
		{ID: 1, Kind: ResourceTool, Provider: DeviceSkillProvider, Reference: reference, Enabled: true},
		{ID: 1, Kind: ResourceSkill, Reference: reference, Enabled: true},
		{ID: 1, Kind: ResourceSkill, Provider: DeviceSkillProvider, Reference: testInvalidDeviceReference, Enabled: true},
	} {
		published := PublishedDeviceConfig{Capabilities: DeviceTypeCapabilities{SkillIDs: []int64{1}}, Skills: []Resource{resource}}
		if got := published.AuthorizedDeviceSkills([]string{reference, testInvalidDeviceReference}); len(got) != 0 {
			t.Fatalf("unexpected authorization: %v", got)
		}
	}
}
