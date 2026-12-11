package devicehttp

import (
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const voiceLogPreviewRunes = 160

type realtimeSpeechDecision struct {
	accepted     bool
	runes        int
	overlap      float64
	reason       string
	playbackTurn uint64
	playbackTail string
}

func (s *deviceCaptureSession) realtimeCaptureLog(capture *realtimeCapture) *zerolog.Event {
	return log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
		Uint64("capture_id", capture.number)
}

func (s *deviceCaptureSession) realtimeDecisionLog(capture *realtimeCapture, decision realtimeSpeechDecision, text string) *zerolog.Event {
	event := s.realtimeCaptureLog(capture).Str("reason", decision.reason).
		Bool("accepted", decision.accepted).
		Int("recognized_runes", decision.runes).Float64("playback_overlap", decision.overlap).
		Uint64("playback_turn", decision.playbackTurn)
	s.voiceLogText(event, "candidate_preview", text)
	return s.voiceLogText(event, "playback_text_tail", decision.playbackTail)
}

func (s *deviceCaptureSession) voiceLogText(event *zerolog.Event, field, text string) *zerolog.Event {
	// Conversation text is opt-in and bounded. Keep it out of the stored traces.
	if !s.logVoiceText || !event.Enabled() {
		return event
	}
	text = strings.TrimSpace(text)
	runes := 0
	for offset := range text {
		if runes == voiceLogPreviewRunes {
			return event.Str(field, text[:offset]).Bool(field+"_truncated", true)
		}
		runes++
	}
	return event.Str(field, text)
}
