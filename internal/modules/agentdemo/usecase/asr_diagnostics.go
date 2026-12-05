package usecase

import (
	"errors"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// ASRDiagnostics contains only bounded capture and SDK event metadata.
// It never contains raw audio, credentials, or recognition response bodies.
type ASRDiagnostics struct {
	Model          string `json:"model,omitempty"`
	ResourceID     string `json:"resource_id,omitempty"`
	Protocol       string `json:"protocol,omitempty"`
	SampleRate     int    `json:"sample_rate"`
	Channels       int    `json:"channels"`
	UploadBytes    int    `json:"upload_bytes,omitempty"`
	OggBytes       int    `json:"ogg_bytes,omitempty"`
	OggPages       int    `json:"ogg_pages,omitempty"`
	OpusGranuleMS  uint64 `json:"opus_granule_ms,omitempty"`
	Events         int    `json:"events"`
	PartialEvents  int    `json:"partial_events"`
	FinalEvents    int    `json:"final_events"`
	NonemptyEvents int    `json:"nonempty_events"`
}

type asrNoSpeechError struct {
	provider    string
	diagnostics ASRDiagnostics
}

func (*asrNoSpeechError) Error() string { return "no recognizable speech" }

// IsNoSpeech reports that recognition completed without speech.
func IsNoSpeech(err error) bool {
	var empty *asrNoSpeechError
	return errors.As(err, &empty)
}

func (u *VoiceUsecase) noSpeechFailure(format audio.Format, result asrReceiveResult) error {
	cause := &asrNoSpeechError{diagnostics: ASRDiagnostics{
		SampleRate: format.SampleRate, Channels: format.Channels,
		Events: result.events, PartialEvents: result.partials,
		FinalEvents: result.finals, NonemptyEvents: result.textEvents,
	}}
	if caps, ok := u.recognizer.(asr.CapabilityProvider); ok {
		info := caps.Capabilities()
		cause.provider = safeDiagnosticCode(info.Provider)
		cause.diagnostics.Model = safeDiagnosticCode(info.Model)
		cause.diagnostics.ResourceID = safeDiagnosticCode(info.ResourceID)
		cause.diagnostics.Protocol = safeDiagnosticCode(info.Protocol)
	}
	return apperr.WrapBadRequest(cause, cause.Error())
}

func asrEmptyResultFailure(out *ExecutionFailure, err error) bool {
	var empty *asrNoSpeechError
	if !errors.As(err, &empty) {
		return false
	}
	out.Code = "no_speech"
	out.Message = "ASR completed without recognizable speech"
	out.Provider = empty.provider
	out.Operation = "recognition"
	detail := empty.diagnostics
	out.ASR = &detail
	return true
}
