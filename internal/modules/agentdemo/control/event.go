package control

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
