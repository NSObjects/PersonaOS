// Package speech converts authorized semantic controls into Seed inline text.
// It never parses model output or executes device controls.
package speech

import (
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
)

// Issue describes a recovered speech-state error, independent of framing.
type Issue string

// Speech directions have no vendor-independent reset.
const (
	UnsupportedReset  Issue = "unsupported_reset"
	AdjacentDirection Issue = "adjacent_direction"
	TrailingDirection Issue = "trailing_direction"
	PendingLimit      Issue = "pending_limit"
	UnsupportedEvent  Issue = "unsupported_event"
)

const maxPending = 256

var literalReplacer = strings.NewReplacer("[", "", "]", "")

// LiteralText protects Seed's native inline syntax in ordinary text. This
// intentionally preserves the existing conservative bracket-removal policy.
func LiteralText(text string) string {
	return literalReplacer.Replace(text)
}

// Encoder belongs to one speech synthesis session. It accepts authorized
// semantic events, retaining a direction until actual speech follows. It
// keeps the active direction across assistant messages, but never carries
// an unfulfilled direction across a message boundary.
type Encoder struct {
	pending      []control.Event
	pendingBytes int
	active       bool
}

// Write returns native Seed inline text ready for submission. It does not
// buffer or reparse LLM markers; the caller owns the protocol Decoder.
func (e *Encoder) Write(event control.Event) (string, Issue) {
	if event.Kind != control.Text && !seedSupports(event) {
		return "", UnsupportedEvent
	}
	switch event.Kind {
	case control.Voice:
		return e.direction(event)
	case control.Sound:
		return e.sound(event)
	case control.Text:
		return e.text(event.Value)
	default:
		return "", UnsupportedEvent
	}
}

func (e *Encoder) direction(event control.Event) (string, Issue) {
	if event.Value == naturalCode {
		if e.active || len(e.pending) != 0 {
			return "", UnsupportedReset
		}
		return "", ""
	}
	if len(e.pending) != 0 {
		return "", AdjacentDirection
	}
	e.pending = append(e.pending, event)
	return "", ""
}

func (e *Encoder) sound(event control.Event) (string, Issue) {
	if len(e.pending) == 0 {
		return nativeTag(event.Value), ""
	}
	if len(e.pending) >= maxPending {
		return e.flush(false) + nativeTag(event.Value), PendingLimit
	}
	e.pending = append(e.pending, event)
	return "", ""
}

func (e *Encoder) text(value string) (string, Issue) {
	text := LiteralText(value)
	if text == "" {
		return "", ""
	}
	if len(e.pending) == 0 {
		return text, ""
	}
	if strings.TrimSpace(text) != "" {
		e.active = true
		return e.flush(true) + text, ""
	}
	if len(e.pending) >= maxPending || e.pendingBytes+len(text) > maxPending {
		return e.flush(false) + text, PendingLimit
	}
	e.pending = append(e.pending, control.Event{Kind: control.Text, Value: text})
	e.pendingBytes += len(text)
	return "", ""
}

// FinishMessage discards an orphan direction but retains independent sounds
// and literal whitespace. Already submitted voice style cannot be reset.
func (e *Encoder) FinishMessage() (string, Issue) {
	if len(e.pending) == 0 {
		return "", ""
	}
	return e.flush(false), TrailingDirection
}

func (e *Encoder) flush(includeDirection bool) string {
	var out strings.Builder
	for _, event := range e.pending {
		switch event.Kind {
		case control.Text:
			out.WriteString(event.Value)
		case control.Sound:
			out.WriteString(nativeTag(event.Value))
		case control.Voice:
			if includeDirection {
				out.WriteString(nativeTag(event.Value))
			}
		}
	}
	e.pending = nil
	e.pendingBytes = 0
	return out.String()
}

func nativeTag(code string) string {
	return "[" + strings.ReplaceAll(code, "_", " ") + "]"
}
