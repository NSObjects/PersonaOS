package usecase

import (
	"slices"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speechprotocol"
)

const (
	probeForward = "action:forward"
	probeLeft    = "action:turn_left"
	probeWave    = "action:wave"
	probeHappy   = "expression:happy"
	maxProbeCode = 80

	probeEventDevice = "device"
	probeEventText   = "text"
	probeEventVoice  = "voice"
)

type skillProbeEvent struct {
	kind  string
	value string
}

// skillProbeDecoder is deliberately experiment-only. It preserves framed
// speech controls and literal escapes for the existing speech decoder, while
// device markers are recognized independently of the selected TTS provider.
type skillProbeDecoder struct {
	allowed    []string
	expressive bool
	voice      speechprotocol.Decoder
	prefix     string
	discard    bool
	events     []skillProbeEvent
	invalid    int
	plain      strings.Builder
	spoken     strings.Builder
}

func (d *skillProbeDecoder) voiceTokens(tokens []speechprotocol.Token, issues []speechprotocol.Issue) {
	d.invalid += len(issues)
	for _, token := range tokens {
		if token.Kind == speechprotocol.Text {
			d.plain.WriteString(token.Value)
			d.spoken.WriteString(token.Value)
			if strings.TrimSpace(token.Value) != "" {
				d.events = append(d.events, skillProbeEvent{kind: probeEventText, value: token.Value})
			}
		} else {
			d.spoken.WriteByte('[')
			d.spoken.WriteString(token.Value)
			d.spoken.WriteByte(']')
			d.events = append(d.events, skillProbeEvent{kind: probeEventVoice, value: token.Value})
		}
	}
}

func (d *skillProbeDecoder) text(s string) {
	d.voiceTokens(d.voice.Write(s))
}

func (d *skillProbeDecoder) marker(code string) {
	if slices.Contains(d.allowed, code) {
		d.events = append(d.events, skillProbeEvent{kind: probeEventDevice, value: code})
		return
	}
	if d.expressive && len(code) == 2 && code[0] >= '0' && code[0] <= '9' && code[1] >= '0' && code[1] <= '9' {
		d.text("@{" + code + "}")
		return
	}
	d.invalid++
}

// write processes complete markers in arrival order, never buffering an
// unbounded malformed marker. An escaped @ remains escaped for the voice parser.
func (d *skillProbeDecoder) write(delta string) {
	buf := d.prefix + delta
	d.prefix = ""
	for len(buf) > 0 {
		if d.discard {
			end := strings.IndexByte(buf, '}')
			if end < 0 {
				return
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
			d.text(buf[:end])
			buf = buf[end:]
			continue
		}
		if len(buf) == 1 {
			d.prefix = buf
			return
		}
		if buf[1] == '@' {
			d.text(buf[:2])
			buf = buf[2:]
			continue
		}
		if buf[1] != '{' {
			d.text(buf[:2])
			buf = buf[2:]
			continue
		}
		end := strings.IndexByte(buf, '}')
		if end < 0 {
			if len(buf) > maxProbeCode+2 {
				d.invalid++
				d.discard = true
			} else {
				d.prefix = buf
			}
			return
		}
		if end-2 > maxProbeCode {
			d.invalid++
		} else {
			d.marker(buf[2:end])
		}
		buf = buf[end+1:]
	}
}

func (d *skillProbeDecoder) finish() {
	if d.prefix == "@" {
		d.text(d.prefix)
	} else if d.prefix != "" {
		d.invalid++
	}
	d.prefix = ""
	d.voiceTokens(d.voice.Finish())
}

func (d *skillProbeDecoder) selected() []string {
	var out []string
	for _, event := range d.events {
		if event.kind == probeEventDevice {
			out = append(out, event.value)
		}
	}
	return out
}

func TestSkillProbeStreamingBoundaries(t *testing.T) {
	raw := "@{action:forward}@{08}你好@{action:turn_left}呀@@{action:wave}"
	for i := 0; i <= len(raw); i++ {
		d := skillProbeDecoder{allowed: []string{probeForward, probeLeft, probeWave}, expressive: true}
		d.write(raw[:i])
		d.write(raw[i:])
		d.finish()
		if d.invalid != 0 || !slices.Equal(d.selected(), []string{probeForward, probeLeft}) ||
			d.plain.String() != "你好呀@{action:wave}" || d.spoken.String() != "[happy]你好呀@{action:wave}" {
			t.Fatalf("split=%d events=%v invalid=%d plain=%q spoken=%q", i, d.events, d.invalid, d.plain.String(), d.spoken.String())
		}
		if d.events[0].kind != probeEventDevice || d.events[0].value != probeForward {
			t.Fatalf("split=%d first event=%v", i, d.events[0])
		}
	}
}

func TestSkillProbePureActionAndRejection(t *testing.T) {
	d := skillProbeDecoder{allowed: []string{probeForward}}
	d.write("@{action:for")
	if len(d.events) != 0 {
		t.Fatal("partial marker executed")
	}
	d.write("ward}")
	if !slices.Equal(d.selected(), []string{probeForward}) || d.plain.Len() != 0 || d.spoken.Len() != 0 {
		t.Fatalf("complete marker not dispatched immediately: %v", d.events)
	}
	d.write("@{action:wave}@{bogus}@{" + strings.Repeat("x", maxProbeCode+1))
	d.write("}后@{action:for")
	d.finish()
	if d.invalid != 4 || d.plain.String() != "后" || !slices.Equal(d.selected(), []string{probeForward}) {
		t.Fatalf("rejection: invalid=%d plain=%q events=%v", d.invalid, d.plain.String(), d.events)
	}
}

func TestSkillProbeLiteralAndProviderIndependence(t *testing.T) {
	for _, expressive := range []bool{false, true} {
		d := skillProbeDecoder{allowed: []string{probeHappy}, expressive: expressive}
		d.write("@{expression:happy}邮件 demo@example.com @@{action:wave}")
		d.finish()
		if d.invalid != 0 || !slices.Equal(d.selected(), []string{probeHappy}) ||
			d.plain.String() != "邮件 demo@example.com @{action:wave}" {
			t.Fatalf("expressive=%t plain=%q events=%v invalid=%d", expressive, d.plain.String(), d.events, d.invalid)
		}
	}
}
