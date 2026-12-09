// Package contextregistry describes the bounded runtime data sources available
// to a single prompt compilation. It owns no shared session state or IO.
package contextregistry

// Source is a code-owned identifier used in compiler diagnostics.
type Source string

const (
	// SourceMemory is an already recalled owner/character memory summary.
	SourceMemory Source = "memory"
	// SourceDeviceActions is a trusted authenticated connection observation.
	SourceDeviceActions Source = "device_actions"
	// SourcePerception is optional current-turn speech perception.
	SourcePerception Source = "perception"
)

// Scope describes the producer's existing isolation boundary, not authorization.
type Scope string

const (
	// ScopeOwnerCharacter identifies memory isolated by owner and character.
	ScopeOwnerCharacter Scope = "owner_character"
	// ScopeDeviceConnection identifies facts owned by the authenticated device connection.
	ScopeDeviceConnection Scope = "device_connection"
	// ScopeTurn identifies observations restricted to the current input.
	ScopeTurn Scope = "turn"
)

// Entry contains data already prepared by its producer, not system instructions.
type Entry struct {
	Source Source
	Scope  Scope
	Text   string
}

// Snapshot is an immutable value containing only current-turn resolved data.
// The zero value is empty. Callers must not reuse snapshots across turns.
type Snapshot struct {
	memory        string
	deviceActions string
	perception    string
}

// NewSnapshot accepts existing bounded producer outputs. The producers remain
// responsible for scope validation, freshness, retention and authorization.
func NewSnapshot(memory, deviceActions, perception string) Snapshot {
	return Snapshot{memory: memory, deviceActions: deviceActions, perception: perception}
}

// Legacy preserves historical instruction order. Only the compatibility
// compiler path may render these entries into legacy instructions.
func (s Snapshot) Legacy() []Entry {
	return nonempty(
		Entry{SourceMemory, ScopeOwnerCharacter, s.memory},
		Entry{SourceDeviceActions, ScopeDeviceConnection, s.deviceActions},
		Entry{SourcePerception, ScopeTurn, s.perception},
	)
}

// Structured returns runtime data in budget priority order. The compiler
// decides placement, escaping and omission; none of these entries is required.
func (s Snapshot) Structured() []Entry {
	return nonempty(
		Entry{SourceDeviceActions, ScopeDeviceConnection, s.deviceActions},
		Entry{SourcePerception, ScopeTurn, s.perception},
		Entry{SourceMemory, ScopeOwnerCharacter, s.memory},
	)
}

func nonempty(entries ...Entry) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if entry.Text != "" {
			out = append(out, entry)
		}
	}
	return out
}
