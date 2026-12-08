// Package control decodes framed character output without executing it.
package control

import "strings"

// Kind identifies the destination of a decoded event.
type Kind string

// The protocol has four control namespaces and ordinary dialog text.
const (
	Text       Kind = "text"
	Voice      Kind = "voice"
	Sound      Kind = "sound"
	Action     Kind = "action"
	Expression Kind = "expression"
)

// Event contains literal text or a syntactically valid control code. A control
// event is a candidate, not an authorization or an execution receipt.
type Event struct {
	Kind  Kind
	Value string
}

// Issue describes rejected syntax without retaining model-supplied payloads.
type Issue string

// Protocol issues are diagnostic and are not part of dialog text.
const (
	MalformedMarker  Issue = "malformed_marker"
	UnknownNamespace Issue = "unknown_namespace"
	IncompleteMarker Issue = "incomplete_marker"
)

const (
	maxCodeBytes   = 64
	maxMarkerBytes = len("expression:") + maxCodeBytes
)

// Decoder is owned by one assistant message. Its zero value is ready to use.
// Text fragments retain their input bytes, and control events are emitted only
// after a complete marker. The caller must authorize every control separately.
type Decoder struct {
	prefix  string
	discard bool
	closed  bool
}

// Write consumes the next fragment. Complete events are returned in wire order.
// The only buffered bytes are a possible marker prefix; oversized markers are
// discarded through the next closing brace without retaining their payload.
func (d *Decoder) Write(delta string) ([]Event, []Issue) {
	if d.closed {
		return nil, nil
	}
	var out []Event
	var issues []Issue
	buf := d.prefix + delta
	d.prefix = ""
	for len(buf) > 0 {
		if d.discard {
			end := strings.IndexByte(buf, '}')
			if end < 0 {
				break
			}
			d.discard = false
			buf = buf[end+1:]
			continue
		}
		if buf[0] != '@' {
			end := strings.IndexByte(buf, '@')
			if end < 0 {
				end = len(buf)
			}
			out = append(out, Event{Kind: Text, Value: buf[:end]})
			buf = buf[end:]
			continue
		}
		buf = d.consumeAt(buf, &out, &issues)
	}
	return out, issues
}

func (d *Decoder) consumeAt(buf string, out *[]Event, issues *[]Issue) string {
	if len(buf) == 1 {
		d.prefix = "@"
		return ""
	}
	if buf[1] == '@' {
		*out = append(*out, Event{Kind: Text, Value: "@"})
		return buf[2:]
	}
	if buf[1] != '{' {
		*out = append(*out, Event{Kind: Text, Value: "@"})
		return buf[1:]
	}
	end := strings.IndexByte(buf, '}')
	if end < 0 {
		if len(buf)-2 > maxMarkerBytes {
			*issues = append(*issues, MalformedMarker)
			d.discard = true
		} else {
			// Avoid retaining the backing storage of a large text fragment.
			d.prefix = strings.Clone(buf)
		}
		return ""
	}
	event, issue := parseMarker(buf[2:end])
	if issue != "" {
		*issues = append(*issues, issue)
	} else {
		*out = append(*out, event)
	}
	return buf[end+1:]
}

func parseMarker(marker string) (Event, Issue) {
	if len(marker) > maxMarkerBytes {
		return Event{}, MalformedMarker
	}
	namespace, code, ok := strings.Cut(marker, ":")
	if !ok || !validCode(namespace) || !validCode(code) {
		return Event{}, MalformedMarker
	}
	kind := Kind(namespace)
	switch kind {
	case Voice, Sound, Action, Expression:
		return Event{Kind: kind, Value: code}, ""
	default:
		return Event{}, UnknownNamespace
	}
}

func validCode(code string) bool {
	if len(code) == 0 || len(code) > maxCodeBytes {
		return false
	}
	for i := range len(code) {
		c := code[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

// Finish ends this message, preserving a trailing literal @ but rejecting an
// unfinished marker. An oversized marker has already been diagnosed by Write.
// Subsequent calls to Write or Finish do not emit events.
func (d *Decoder) Finish() ([]Event, []Issue) {
	if d.closed {
		return nil, nil
	}
	d.closed = true
	prefix := d.prefix
	d.prefix = ""
	d.discard = false
	switch prefix {
	case "@":
		return []Event{{Kind: Text, Value: "@"}}, nil
	case "":
		return nil, nil
	default:
		return nil, []Issue{IncompleteMarker}
	}
}
