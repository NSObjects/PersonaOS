package speech

import (
	"slices"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
)

const naturalCode = "natural"

// These are the existing Seed inline tag mappings, not a claim that every
// voice realizes every direction acoustically. An extension of the semantic
// vocabulary alone must not advertise unsupported provider controls.
var seedDirections = [...]string{
	naturalCode, "angry", "crying", "desperate", "disgusted", "excited", "fearful",
	"frustrated", "happy", "muttering", "nervous", "panicked", "sad", "sarcastic",
	"shouting", "stammering", "surprised", "tired", "trembling", "whispering",
}

var seedSounds = [...]string{
	"chuckles", "clears_throat", "coughs", "exhales_sharply", "gasps", "giggles",
	"groans", "inhales_deeply", "laughs", "pants", "scoffs", "sighs", "sneezes",
	"sniffs", "sobs", "wheezing", "yawns",
}

func seedSupports(event control.Event) bool {
	switch event.Kind {
	case control.Voice:
		return slices.Contains(seedDirections[:], event.Value)
	case control.Sound:
		return slices.Contains(seedSounds[:], event.Value)
	default:
		return false
	}
}

// SeedCapabilities intersects the semantic catalog with the supported native
// tag mapping. The caller must first confirm a compatible Seed inline client.
func SeedCapabilities() control.Capabilities {
	catalog := control.SpeechVocabulary()
	selected := make([]control.Capability, 0, len(catalog))
	for _, item := range catalog {
		if seedSupports(control.Event{Kind: item.Kind, Value: item.Code}) {
			selected = append(selected, item)
		}
	}
	return control.NewCapabilities(selected)
}
