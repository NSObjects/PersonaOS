package usecase

import (
	"slices"
	"strings"

	"github.com/NSObjects/go-speech/tts"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speech"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// Select the Seed speech protocol automatically for compatible duplex clients.
// SDK format support alone does not establish voice-level acoustic support.
func expressiveVoiceEnabled(provider string, client tts.DuplexSynthesizer) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "volcengine" && provider != domain.Seed3CloneProvider {
		return false
	}
	caps, ok := client.(tts.CapabilityProvider)
	if !ok {
		return false
	}
	return slices.Contains(caps.Capabilities().DuplexTextFormats, tts.TextInlineTag)
}

const maxPendingSeedText = 4096

// The existing Seed inline gate is retained until per-voice capability data
// is available. The semantic catalog is not a claim of acoustic verification.
func newExpressiveControlOutput(send func(string, bool) error, markText func(string)) *controlReplyOutput {
	var encoder speech.Encoder
	var pending strings.Builder
	collect := func(text string, issue speech.Issue) {
		if issue != "" {
			log.Warn().Str("issue", string(issue)).Msg("speech control recovered")
		}
		pending.WriteString(text)
	}
	flush := func() error {
		if pending.Len() == 0 {
			return nil
		}
		text := pending.String()
		pending.Reset()
		return send(text, false)
	}
	return &controlReplyOutput{
		capabilities: speech.SeedCapabilities(),
		emit: func(event control.Event) error {
			if event.Kind == control.Text {
				markText(event.Value)
			}
			collect(encoder.Write(event))
			// Keep native tags with the following text as before. Bound an
			// abnormal sound-only stream without delaying normal speech.
			if event.Kind == control.Text && strings.TrimSpace(speech.LiteralText(event.Value)) != "" || pending.Len() >= maxPendingSeedText {
				return flush()
			}
			return nil
		},
		finish: func() error {
			collect(encoder.FinishMessage())
			return flush()
		},
	}
}
