package usecase

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// deviceControlTurn pins the connection's fixed bindings to the applied
// snapshot. Only the serialized reply sender mutates its attempt ledger.
type deviceControlTurn struct {
	capabilities control.Capabilities
	references   map[control.Event]string
	dispatch     func(string) error
	attempts     map[control.Kind]deviceControlAttempt
	sent         int
}

// One attempt per enabled kind in the Demo. An exact repeat of a
// successfully submitted reference is idempotent; an ambiguous write is not.
type deviceControlAttempt struct {
	reference string
	sent      bool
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
	return &deviceControlTurn{
		capabilities: capabilities, references: references, dispatch: plan.Dispatch,
		attempts: make(map[control.Kind]deviceControlAttempt, 2),
	}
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
	if !ok || !t.capabilities.Allows(event) {
		err := apperr.NewBadRequest("device control is unavailable")
		startControlDecision(ctx, event.Kind, "")(DeviceControlUnauthorized, err)
		return err
	}
	finish := startControlDecision(ctx, event.Kind, ref)
	if prior, attempted := t.attempts[event.Kind]; attempted {
		if prior.sent && prior.reference == ref {
			finish(DeviceControlDuplicateIgnored, nil)
			return nil
		}
		// A different command was not submitted, or the first attempt was
		// ambiguous. Do not speak a dependent acknowledgement or retry.
		err := apperr.NewBadRequest("device control exceeds per-kind attempt budget")
		finish(DeviceControlBudgetExceeded, err)
		return err
	}
	t.attempts[event.Kind] = deviceControlAttempt{reference: ref}
	if err := t.dispatch(ref); err != nil {
		finish(DeviceControlDispatchFailed, err)
		return err
	}
	t.attempts[event.Kind] = deviceControlAttempt{reference: ref, sent: true}
	t.sent++
	finish(DeviceControlSubmitted, nil)
	return reportDeviceReplyProgress(ctx)
}

func replyControlInstruction(ctx context.Context, in ChatInput) string {
	var instruction string
	if in.controlReply != nil {
		instruction = in.controlReply.capabilities.Instruction()
	}
	if in.deviceControls != nil {
		instruction += in.deviceControls.budgetInstruction()
	} else if IsDeviceReply(ctx) {
		instruction += "\n当前设备没有可执行的动作或表情能力，不要声称已经执行设备动作。"
	}
	return instruction
}

// budgetInstruction is generated from the same authorized kinds as submit.
// Connection cooldown and the transport's final fences remain independent.
func (t *deviceControlTurn) budgetInstruction() string {
	var b strings.Builder
	if t.capabilities.HasKind(control.Action) {
		b.WriteString("\n本轮动作最多一次。")
	}
	if t.capabilities.HasKind(control.Expression) {
		b.WriteString("\n本轮表情最多一次。")
	}
	b.WriteString("不能自动重复下发，不能声称物理执行已完成。")
	return b.String()
}
