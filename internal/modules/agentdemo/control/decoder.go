// Package control decodes framed character output without executing it.
package control

import "strings"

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
			end := strings.IndexByte(buf, markerClose)
			if end < 0 {
				break
			}
			d.discard = false
			buf = buf[end+1:]
			continue
		}
		if buf[0] != markerSigil {
			end := strings.IndexByte(buf, markerSigil)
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
		d.prefix = string(markerSigil)
		return ""
	}
	if buf[1] == markerSigil {
		*out = append(*out, Event{Kind: Text, Value: string(markerSigil)})
		return buf[2:]
	}
	if buf[1] != markerOpen {
		*out = append(*out, Event{Kind: Text, Value: string(markerSigil)})
		return buf[1:]
	}
	end := strings.IndexByte(buf, markerClose)
	if end < 0 {
		if len(buf)-len(markerStart) > maxMarkerBytes {
			*issues = append(*issues, MalformedMarker)
			d.discard = true
		} else {
			// Avoid retaining the backing storage of a large text fragment.
			d.prefix = strings.Clone(buf)
		}
		return ""
	}
	event, issue := parseMarker(buf[len(markerStart):end])
	if issue != "" {
		*issues = append(*issues, issue)
	} else {
		*out = append(*out, event)
	}
	return buf[end+1:]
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
	case string(markerSigil):
		return []Event{{Kind: Text, Value: string(markerSigil)}}, nil
	case "":
		return nil, nil
	default:
		return nil, []Issue{IncompleteMarker}
	}
}
