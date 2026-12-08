package domain

import (
	"regexp"
	"slices"
	"strings"
)

// DeviceSkillProvider identifies a Skill that executes on hardware rather
// than loading instructions into the Agent.
const DeviceSkillProvider = "device"

// DeviceSkillKind identifies a stored device capability, independent of
// the model's output framing and the hardware transport.
type DeviceSkillKind string

// Supported device capability kinds.
const (
	DeviceSkillAction     DeviceSkillKind = "action"
	DeviceSkillExpression DeviceSkillKind = "expression"
)

var deviceSkillCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ParseDeviceSkillReference resolves a stable catalog reference, not a model
// output marker. No normalization or guessed capability is permitted.
func ParseDeviceSkillReference(reference string) (DeviceSkillKind, string, bool) {
	namespace, code, ok := strings.Cut(reference, ":")
	if !ok || !deviceSkillCodePattern.MatchString(code) {
		return "", "", false
	}
	kind := DeviceSkillKind(namespace)
	switch kind {
	case DeviceSkillAction, DeviceSkillExpression:
		return kind, code, true
	default:
		return "", "", false
	}
}

// ValidDeviceSkillReference accepts a single, opaque firmware command code.
// The minimal contract has no arbitrary arguments or executable payloads.
func ValidDeviceSkillReference(reference string) bool {
	_, _, ok := ParseDeviceSkillReference(reference)
	return ok
}

// AuthorizedDeviceSkills intersects the applied resource selection with the
// exact capabilities of one connected device. A hardware capability is not
// an authorization; an authorized resource alone is not hardware support.
func (p PublishedDeviceConfig) AuthorizedDeviceSkills(supported []string) []Resource {
	var authorized []Resource
	for _, resource := range p.Skills {
		if !resource.Enabled || resource.Kind != ResourceSkill || resource.Provider != DeviceSkillProvider ||
			!ValidDeviceSkillReference(resource.Reference) || !slices.Contains(p.Capabilities.SkillIDs, resource.ID) ||
			!slices.Contains(supported, resource.Reference) {
			continue
		}
		authorized = append(authorized, resource)
	}
	return authorized
}
