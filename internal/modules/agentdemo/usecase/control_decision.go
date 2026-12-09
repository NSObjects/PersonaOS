package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// DeviceControlDecision describes an Agent decision, not a transport receipt.
// An unauthorized candidate never carries its model-generated reference.
type DeviceControlDecision struct {
	Kind      control.Kind `json:"kind"`
	Reference string       `json:"reference,omitempty"`
	Outcome   string       `json:"outcome"`
}

// Supported Agent decision outcomes, independent of device acknowledgements.
const (
	DeviceControlSubmitted        = "submitted"
	DeviceControlDuplicateIgnored = "duplicate_ignored"
	DeviceControlBudgetExceeded   = "budget_exceeded"
	DeviceControlDispatchFailed   = "dispatch_failed"
	DeviceControlUnauthorized     = "unauthorized"
)

// Valid checks the bounded metadata allowed to survive device trace redaction.
func (d DeviceControlDecision) Valid() bool {
	if d.Kind != control.Action && d.Kind != control.Expression {
		return false
	}
	switch d.Outcome {
	case DeviceControlUnauthorized:
		return d.Reference == ""
	case DeviceControlSubmitted, DeviceControlDuplicateIgnored, DeviceControlBudgetExceeded, DeviceControlDispatchFailed:
		kind, _, ok := domain.ParseDeviceSkillReference(d.Reference)
		return ok && control.Kind(kind) == d.Kind
	default:
		return false
	}
}

func startControlDecision(ctx context.Context, kind control.Kind, reference string) func(string, error) {
	stage := startExecutionStage(ctx, "device_skill", "Device control dispatch", reference)
	return func(outcome string, err error) {
		decision := DeviceControlDecision{Kind: kind, Reference: reference, Outcome: outcome}
		if decision.Valid() {
			stage.event.ControlDecision = &decision
		}
		stage.finish("", err)
	}
}
