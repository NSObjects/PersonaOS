package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	maxDeferredControlEvents = 256
	maxDeferredControlBytes  = 8192
)

// deviceCommitGate belongs to one Assistant message. A possible Tool Call
// delays the first authorized device event and every subsequent event, so
// dependent speech cannot overtake a device action or falsely acknowledge it.
// Neither this gate nor the Decoder authorizes physical execution.
type deviceCommitGate struct {
	enabled bool
	pending []control.Event
	bytes   int
}

func isDeviceControl(event control.Event) bool {
	return event.Kind == control.Action || event.Kind == control.Expression
}

func (g *deviceCommitGate) write(ctx context.Context, event control.Event, deliver func(control.Event) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !g.enabled || len(g.pending) == 0 && !isDeviceControl(event) {
		return deliver(event)
	}
	if len(g.pending) >= maxDeferredControlEvents || len(event.Value) > maxDeferredControlBytes-g.bytes {
		// Fail closed instead of speaking a dependent acknowledgement after
		// silently dropping its action. The turn owner handles cancellation.
		g.pending = nil
		g.bytes = 0
		return apperr.NewBadRequest("deferred device control output is too long")
	}
	g.pending = append(g.pending, event)
	g.bytes += len(event.Value)
	return nil
}

func (g *deviceCommitGate) finish(ctx context.Context, toolCalling bool, deliver func(control.Event) error) error {
	pending := g.pending
	g.pending = nil
	g.bytes = 0
	if err := ctx.Err(); err != nil {
		return err
	}
	if toolCalling {
		return nil
	}
	for _, event := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := deliver(event); err != nil {
			return err
		}
	}
	return nil
}
