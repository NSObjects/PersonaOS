// Package speechprotocol decodes the character model's framed speech controls.
// It is independent of model providers, TTS providers and transport.
package speechprotocol

import (
	"strings"
)

// Kind distinguishes literal dialog from a speech control.
type Kind uint8

// Token kinds distinguish text from the two types of speech controls.
const (
	Text Kind = iota
	Direction
	Event
)

// Token carries either literal UTF-8 text or an allowlisted control name.
type Token struct {
	Kind  Kind
	Value string
}

// Issue reports a rejected control. Issues are diagnostic, not spoken text.
type Issue string

// Protocol issues describe recoverable syntax or control errors.
const (
	UnknownCode       Issue = "unknown_code"
	MalformedCode     Issue = "malformed_code"
	IncompleteCode    Issue = "incomplete_code"
	UnsupportedReset  Issue = "unsupported_reset"
	AdjacentDirection Issue = "adjacent_direction"
	TrailingDirection Issue = "trailing_direction"
	PendingLimit      Issue = "pending_limit"
)

// The IDs are the frozen B-framed experiment vocabulary: never reorder.
// 00 is an initial natural marker, not a provider reset.
var directions = [...]string{
	"angry", "crying", "desperate", "disgusted", "excited", "fearful",
	"frustrated", "happy", "muttering", "nervous", "panicked", "sad",
	"sarcastic", "shouting", "stammering", "surprised", "tired",
	"trembling", "whispering",
}

var events = [...]string{
	"chuckles", "clears throat", "coughs", "exhales sharply", "gasps",
	"giggles", "groans", "inhales deeply", "laughs", "pants", "scoffs",
	"sighs", "sneezes", "sniffs", "sobs", "wheezing", "yawns",
}

const maxPending = 256

// Decoder belongs to a single reply and is not concurrent-safe.
// Write accepts successive UTF-8 fragments. Finish must be called once.
// Only an exact @{NN} is a control; @@ quotes a literal @. Ordinary @ and
// brackets remain literal text. Invalid controls are diagnosed and omitted,
// not spoken or translated into another emotion.
type Decoder struct {
	prefix       string
	pending      []Token
	pendingBytes int
	active       bool
	closed       bool
}

// Write returns newly available tokens, in order, and any protocol issues.
// A direction is delayed until actual spoken text arrives.
func (d *Decoder) Write(delta string) ([]Token, []Issue) {
	if d.closed {
		return nil, nil
	}
	return d.consume(delta, false)
}

// Finish flushes literal suffixes and drops directions without subsequent
// speech. It does not drop independent human sound events.
func (d *Decoder) Finish() ([]Token, []Issue) {
	if d.closed {
		return nil, nil
	}
	d.closed = true
	return d.consume("", true)
}

func (d *Decoder) consume(delta string, final bool) ([]Token, []Issue) {
	var out []Token
	var issues []Issue
	buf := d.prefix + delta
	d.prefix = ""
	for len(buf) > 0 {
		if buf[0] != '@' {
			n := strings.IndexByte(buf, '@')
			if n < 0 {
				n = len(buf)
			}
			d.text(buf[:n], &out, &issues)
			buf = buf[n:]
			continue
		}
		if len(buf) == 1 {
			if final {
				d.text("@", &out, &issues)
			} else {
				d.prefix = buf
			}
			break
		}
		if buf[1] == '@' {
			d.text("@", &out, &issues)
			buf = buf[2:]
			continue
		}
		if buf[1] != '{' {
			d.text("@", &out, &issues)
			buf = buf[1:]
			continue
		}
		var waiting bool
		buf, waiting = d.consumeMarker(buf, final, &out, &issues)
		if waiting {
			break
		}
	}
	if final && len(d.pending) != 0 {
		d.dropPendingDirection(&out)
		issues = append(issues, TrailingDirection)
	}
	return out, issues
}

func (d *Decoder) consumeMarker(buf string, final bool, out *[]Token, issues *[]Issue) (string, bool) {
	// A reserved marker may span chunks. Hold only its possible prefix.
	n := 2
	for n < len(buf) && n < 4 && buf[n] >= '0' && buf[n] <= '9' {
		n++
	}
	if n == len(buf) {
		if final {
			*issues = append(*issues, IncompleteCode)
		} else {
			d.prefix = buf
		}
		return "", true
	}
	if n == 4 && buf[n] == '}' {
		code := int(buf[2]-'0')*10 + int(buf[3]-'0')
		d.control(code, out, issues)
		return buf[5:], false
	}
	// Malformed reserved syntax: drop the introducer and its numeric
	// prefix; consume a closing brace if present. Preserve remaining
	// ordinary text rather than swallowing a whole reply.
	*issues = append(*issues, MalformedCode)
	if buf[n] == '}' {
		n++
	}
	return buf[n:], false
}

func (d *Decoder) control(code int, out *[]Token, issues *[]Issue) {
	switch {
	case code == 0:
		if d.active || len(d.pending) != 0 {
			*issues = append(*issues, UnsupportedReset)
		}
	case code <= len(directions):
		if len(d.pending) != 0 {
			// Keep the first pending direction; no guessed style replacement.
			*issues = append(*issues, AdjacentDirection)
			return
		}
		d.pending = append(d.pending, Token{Direction, directions[code-1]})
	case code <= len(directions)+len(events):
		t := Token{Event, events[code-len(directions)-1]}
		if len(d.pending) == 0 {
			*out = append(*out, t)
		} else if len(d.pending) >= maxPending {
			d.dropPendingDirection(out)
			*issues = append(*issues, PendingLimit)
			*out = append(*out, t)
		} else {
			d.pending = append(d.pending, t)
		}
	default:
		*issues = append(*issues, UnknownCode)
	}
}

func (d *Decoder) text(s string, out *[]Token, issues *[]Issue) {
	if s == "" {
		return
	}
	if len(d.pending) != 0 {
		if strings.TrimSpace(s) == "" {
			if len(d.pending) < maxPending && d.pendingBytes+len(s) <= maxPending {
				d.pending = append(d.pending, Token{Text, s})
				d.pendingBytes += len(s)
				return
			}
			d.dropPendingDirection(out)
			*issues = append(*issues, PendingLimit)
		} else {
			*out = append(*out, d.pending...)
			d.active = true
			d.pending = nil
			d.pendingBytes = 0
		}
	}
	*out = append(*out, Token{Text, s})
}

func (d *Decoder) dropPendingDirection(out *[]Token) {
	for _, token := range d.pending {
		if token.Kind != Direction {
			*out = append(*out, token)
		}
	}
	d.pending = nil
	d.pendingBytes = 0
}

// Plain joins only literal dialog for the UI, history and memory.
func Plain(tokens []Token) string {
	var b strings.Builder
	for _, token := range tokens {
		if token.Kind == Text {
			b.WriteString(token.Value)
		}
	}
	return b.String()
}
