package control

import (
	"slices"
	"strings"
)

// Capability describes a semantic control, not a driver or its parameters.
type Capability struct {
	Kind        Kind
	Code        string
	Description string
}

// Capabilities is a read-only, turn-local selection shared by the prompt and
// execution authorization. The zero value contains no controls.
type Capabilities struct {
	entries []Capability
}

// NewCapabilities validates the selected controls, excludes every occurrence
// of ambiguous references, and fixes a deterministic order. Voice and Sound
// descriptions come from the reviewed vocabulary rather than device metadata.
func NewCapabilities(selected []Capability) Capabilities {
	counts := make(map[Event]int, len(selected))
	for _, item := range selected {
		counts[Event{Kind: item.Kind, Value: item.Code}]++
	}
	entries := make([]Capability, 0, len(selected))
	for _, item := range selected {
		if counts[Event{Kind: item.Kind, Value: item.Code}] != 1 {
			continue
		}
		if valid, ok := validateCapability(item); ok {
			entries = append(entries, valid)
		}
	}
	slices.SortFunc(entries, func(a, b Capability) int {
		if a.Kind != b.Kind {
			return strings.Compare(string(a.Kind), string(b.Kind))
		}
		return strings.Compare(a.Code, b.Code)
	})
	return Capabilities{entries: entries}
}

func validateCapability(item Capability) (Capability, bool) {
	if !validCode(item.Code) {
		return Capability{}, false
	}
	switch item.Kind {
	case Voice, Sound:
		for _, entry := range speechVocabulary {
			if entry.Kind == item.Kind && entry.Code == item.Code {
				return entry, true
			}
		}
	case Action, Expression:
		item.Description = strings.TrimSpace(item.Description)
		return item, item.Description != ""
	}
	return Capability{}, false
}

// Allows reports whether a syntactically decoded control is in the selected
// vocabulary. Literal Text is not a control and must bypass this check.
func (c Capabilities) Allows(event Event) bool {
	for _, entry := range c.entries {
		if entry.Kind == event.Kind && entry.Code == event.Value {
			return true
		}
	}
	return false
}

// Entries returns an independent copy, not the internal authorization slice.
func (c Capabilities) Entries() []Capability {
	return slices.Clone(c.entries)
}

// HasKind reports whether the turn exposes any controls in a namespace.
func (c Capabilities) HasKind(kind Kind) bool {
	for _, entry := range c.entries {
		if entry.Kind == kind {
			return true
		}
	}
	return false
}
