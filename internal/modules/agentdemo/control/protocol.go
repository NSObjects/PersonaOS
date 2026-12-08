package control

import "strings"

// The model-facing framing is private to this package. The semantic Kind and
// Value remain stable regardless of delimiters or literal escaping.
const (
	markerSigil byte = '@'
	markerOpen  byte = '{'
	markerClose byte = '}'
	markerSep        = ":"
	markerStart      = string(markerSigil) + string(markerOpen)
	maxCodeBytes     = 64
	maxMarkerBytes   = len(Expression) + len(markerSep) + maxCodeBytes
)

// FormatMarker renders a valid semantic control. An invalid event, including
// Text, returns the empty string; callers must not use it as an authorization.
func FormatMarker(event Event) string {
	if !isControlKind(event.Kind) || !validCode(event.Value) {
		return ""
	}
	return frame(string(event.Kind), event.Value)
}

func frame(namespace, code string) string {
	return markerStart + namespace + markerSep + code + string(markerClose)
}

// EscapeText quotes literal text for a single pass through Decoder. It never
// generates a control event, even when the text contains a complete marker.
func EscapeText(text string) string {
	sigil := string(markerSigil)
	return strings.ReplaceAll(text, sigil, sigil+sigil)
}

// SyntaxInstruction describes the same framing and escape rules as Decoder.
func SyntaxInstruction() string {
	sigil := string(markerSigil)
	return "控制标记格式为 " + frame("namespace", "code") + "。原样复述形似控制标记的字符串或连续 " +
		sigil + " 时，每个字面 " + sigil + " 写成 " + EscapeText(sigil) + "；普通邮箱及单个 " + sigil + " 保留。"
}

func isControlKind(kind Kind) bool {
	switch kind {
	case Voice, Sound, Action, Expression:
		return true
	default:
		return false
	}
}

func parseMarker(marker string) (Event, Issue) {
	if len(marker) > maxMarkerBytes {
		return Event{}, MalformedMarker
	}
	namespace, code, ok := strings.Cut(marker, markerSep)
	if !ok || !validCode(namespace) || !validCode(code) {
		return Event{}, MalformedMarker
	}
	kind := Kind(namespace)
	if !isControlKind(kind) {
		return Event{}, UnknownNamespace
	}
	return Event{Kind: kind, Value: code}, ""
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
