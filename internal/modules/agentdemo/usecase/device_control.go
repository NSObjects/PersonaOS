package usecase

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const maxDeviceControlsPerTurn = 8

// deviceControlTurn pins the connection's fixed bindings to the applied
// snapshot. Only the serialized reply sender mutates the submission count.
type deviceControlTurn struct {
	capabilities control.Capabilities
	references   map[control.Event]string
	dispatch     func(string) error
	sent         int
}

func newDeviceControlTurn(ctx context.Context, active domain.PublishedDeviceConfig) *deviceControlTurn {
	if !IsDeviceReply(ctx) {
		return nil
	}
	plan := ResolveDeviceSkills(ctx, active)
	if plan.Dispatch == nil || len(plan.Skills) == 0 {
		return nil
	}
	selected := make([]control.Capability, 0, len(plan.Skills))
	references := make(map[control.Event]string, len(plan.Skills))
	for _, item := range plan.Skills {
		kind, code, ok := domain.ParseDeviceSkillReference(item.Reference)
		if !ok {
			continue
		}
		description := strings.TrimSpace(item.Description)
		if description == "" {
			description = strings.TrimSpace(item.Name)
		}
		event := control.Event{Kind: control.Kind(kind), Value: code}
		selected = append(selected, control.Capability{Kind: event.Kind, Code: code, Description: description})
		references[event] = item.Reference
	}
	capabilities := control.NewCapabilities(selected)
	if len(capabilities.Entries()) == 0 {
		return nil
	}
	return &deviceControlTurn{capabilities: capabilities, references: references, dispatch: plan.Dispatch}
}

func (t *deviceControlTurn) count() int {
	if t == nil {
		return 0
	}
	return t.sent
}

func (t *deviceControlTurn) attach(ctx context.Context, output *controlReplyOutput) {
	if t == nil {
		return
	}
	output.capabilities = control.NewCapabilities(append(output.capabilities.Entries(), t.capabilities.Entries()...))
	emit := output.emit
	output.emit = func(event control.Event) error {
		if isDeviceControl(event) {
			return t.submit(ctx, event)
		}
		return emit(event)
	}
}

func (t *deviceControlTurn) submit(ctx context.Context, event control.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ref, ok := t.references[event]
	if !ok || !t.capabilities.Allows(event) || t.sent >= maxDeviceControlsPerTurn {
		return apperr.NewBadRequest("device control is unavailable or exceeds turn limit")
	}
	stage := startExecutionStage(ctx, "device_skill", "Device control dispatch", ref)
	err := t.dispatch(ref)
	if err != nil {
		stage.finish("", err)
		return err
	}
	t.sent++
	stage.finish("sent", nil)
	return reportDeviceReplyProgress(ctx)
}

func replyControlInstruction(ctx context.Context, in ChatInput) string {
	var instruction string
	if in.controlReply != nil {
		instruction = in.controlReply.capabilities.Instruction()
	}
	if IsDeviceReply(ctx) && in.deviceControls == nil {
		instruction += "\n当前设备没有可执行的动作或表情能力，不要声称已经执行设备动作。"
	}
	return instruction
}
