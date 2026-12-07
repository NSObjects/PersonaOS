package domain

import (
	"regexp"
	"slices"
)

// DeviceSkillProvider identifies a Skill that executes on hardware rather
// than loading instructions into the Agent.
const DeviceSkillProvider = "device"

var deviceSkillReferencePattern = regexp.MustCompile(`^(action|expression):[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidDeviceSkillReference accepts a single, opaque firmware command code.
// The minimal contract has no arbitrary arguments or executable payloads.
func ValidDeviceSkillReference(reference string) bool {
	return deviceSkillReferencePattern.MatchString(reference)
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
