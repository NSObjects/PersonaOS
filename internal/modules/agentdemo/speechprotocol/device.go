package speechprotocol

import "strings"

// DeviceFragment is a literal speech fragment or a semantic device reference.
// A device reference still requires authorization by the caller.
type DeviceFragment struct {
	Text      string
	Reference string
}

// DeviceDecoder separates device controls before the existing speech decoder.
// PreserveSpeech keeps valid numeric speech controls and @@ escapes intact for
// the downstream expressive decoder. Otherwise only literal text is emitted.
// One decoder belongs to one reply, not to a device or provider.
type DeviceDecoder struct {
	PreserveSpeech bool
	prefix         string
	discard        bool
	closed         bool
}

const maxDeviceMarker = 75

// Write separates complete markers in arrival order, retaining only a bounded
// possible prefix. Malformed or unknown framed controls are never spoken.
func (d *DeviceDecoder) Write(delta string) ([]DeviceFragment, []Issue) {
	if d.closed {
		return nil, nil
	}
	var out []DeviceFragment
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
			out = append(out, DeviceFragment{Text: buf[:end]})
			buf = buf[end:]
			continue
		}
		buf = d.consumeAt(buf, &out, &issues)
	}
	return out, issues
}

func (d *DeviceDecoder) consumeAt(buf string, out *[]DeviceFragment, issues *[]Issue) string {
	if len(buf) == 1 {
		d.prefix = buf
		return ""
	}
	if buf[1] == '@' {
		text := "@"
		if d.PreserveSpeech {
			text = "@@"
		}
		*out = append(*out, DeviceFragment{Text: text})
		return buf[2:]
	}
	if buf[1] != '{' {
		*out = append(*out, DeviceFragment{Text: "@"})
		return buf[1:]
	}
	end := strings.IndexByte(buf, '}')
	if end < 0 {
		if len(buf) > maxDeviceMarker+2 {
			*issues = append(*issues, MalformedCode)
			d.discard = true
		} else {
			d.prefix = buf
		}
		return ""
	}
	d.marker(buf[2:end], out, issues)
	return buf[end+1:]
}

func (d *DeviceDecoder) marker(code string, out *[]DeviceFragment, issues *[]Issue) {
	if deviceReference(code) {
		*out = append(*out, DeviceFragment{Reference: code})
		return
	}
	if d.PreserveSpeech && len(code) == 2 && code[0] >= '0' && code[0] <= '9' && code[1] >= '0' && code[1] <= '9' {
		*out = append(*out, DeviceFragment{Text: "@{" + code + "}"})
		return
	}
	*issues = append(*issues, UnknownCode)
}

func deviceReference(code string) bool {
	kind, name, ok := strings.Cut(code, ":")
	if !ok || (kind != "action" && kind != "expression") || len(name) == 0 || len(name) > 64 {
		return false
	}
	for i, c := range name {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

// Finish flushes a single literal @ and diagnoses an incomplete control.
func (d *DeviceDecoder) Finish() ([]DeviceFragment, []Issue) {
	if d.closed {
		return nil, nil
	}
	d.closed = true
	if d.prefix == "@" {
		return []DeviceFragment{{Text: "@"}}, nil
	}
	if d.prefix != "" {
		return nil, []Issue{IncompleteCode}
	}
	return nil, nil
}
