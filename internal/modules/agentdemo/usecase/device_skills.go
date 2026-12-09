package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

type deviceSkillResolverKey struct{}

// DeviceSkill describes a semantic command, without transport metadata.
type DeviceSkill struct {
	Reference   string
	Name        string
	Description string
}

// DeviceSkillPlan pins the allowed commands for a single reply. Dispatch
// submits a reference, not a model-supplied method or argument object.
// MaxControls is the connection policy's budget for this reply; zero denies.
type DeviceSkillPlan struct {
	Skills      []DeviceSkill
	MaxControls int
	Dispatch    func(string) error
}

// DeviceSkillResolver derives the plan from the same applied configuration
// used for the Agent. Only the authenticated hardware transport installs it.
type DeviceSkillResolver func(domain.PublishedDeviceConfig) DeviceSkillPlan

// WithDeviceSkillResolver attaches a connection-local resolver to the turn.
func WithDeviceSkillResolver(ctx context.Context, resolve DeviceSkillResolver) context.Context {
	return context.WithValue(ctx, deviceSkillResolverKey{}, resolve)
}

// ResolveDeviceSkills returns no executable commands for ordinary web chat.
func ResolveDeviceSkills(ctx context.Context, active domain.PublishedDeviceConfig) DeviceSkillPlan {
	resolve, ok := ctx.Value(deviceSkillResolverKey{}).(DeviceSkillResolver)
	if !ok || resolve == nil {
		return DeviceSkillPlan{}
	}
	return resolve(active)
}
