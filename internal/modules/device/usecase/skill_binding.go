package usecase

import (
	"encoding/json"
	"slices"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

// DeviceSkillBinding is a resolved, fixed execution target. An action has
// Tool/Arguments; an expression has Emotion. Neither is model-controlled.
type DeviceSkillBinding struct {
	Resource  catalog.Resource
	Tool      string
	Arguments json.RawMessage
	Emotion   string
}

// ResolveDeviceSkillBindings intersects the applied selection, fixed
// administrator bindings and complete connection-local hardware capabilities.
// Expressions require a separate verified display capability list; MCP support
// alone does not establish display or motor support.
func ResolveDeviceSkillBindings(p catalog.PublishedDeviceConfig, tools map[string]xiaozhi.MCPTool, expressions []string) map[string]DeviceSkillBinding {
	bindings := make(map[string]DeviceSkillBinding)
	seen := make(map[string]bool)
	for _, resource := range p.Skills {
		ref := resource.Reference
		if !eligibleDeviceSkill(p, resource) {
			continue
		}
		kind, code, ok := catalog.ParseDeviceSkillReference(ref)
		if !ok {
			continue
		}
		if seen[ref] {
			delete(bindings, ref)
			continue
		}
		seen[ref] = true
		if binding, ok := resolveDeviceBinding(resource, kind, code, tools, expressions); ok {
			bindings[ref] = binding
		}
	}
	return bindings
}

func eligibleDeviceSkill(p catalog.PublishedDeviceConfig, resource catalog.Resource) bool {
	return resource.ID > 0 && resource.Enabled && resource.Kind == catalog.ResourceSkill &&
		resource.Provider == catalog.DeviceSkillProvider &&
		slices.Contains(p.Capabilities.SkillIDs, resource.ID)
}

func resolveDeviceBinding(resource catalog.Resource, kind catalog.DeviceSkillKind, code string, tools map[string]xiaozhi.MCPTool, expressions []string) (DeviceSkillBinding, bool) {
	binding := DeviceSkillBinding{Resource: resource}
	if kind == catalog.DeviceSkillExpression {
		if resource.ToolConfig != "" || !slices.Contains(expressions, code) {
			return DeviceSkillBinding{}, false
		}
		binding.Emotion = code
		return binding, true
	}
	if kind != catalog.DeviceSkillAction {
		return DeviceSkillBinding{}, false
	}
	cfg, err := catalog.ParseDeviceActionConfig(resource.ToolConfig)
	if err != nil || !allowsDemoAction(cfg) {
		return DeviceSkillBinding{}, false
	}
	tool, ok := tools[cfg.Tool]
	if !ok || tool.Name != cfg.Tool || !matchesDeviceSchema(cfg.Arguments, tool.InputSchema) {
		return DeviceSkillBinding{}, false
	}
	args, err := json.Marshal(cfg.Arguments)
	if err != nil {
		return DeviceSkillBinding{}, false
	}
	binding.Tool, binding.Arguments = cfg.Tool, args
	return binding, true
}
