package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/NSObjects/go-speech/asr"
	volcasr "github.com/NSObjects/go-speech/asr/providers/volcengine"
	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/speecherr"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// IsDeviceCaptureIdle reports that the recognizer expired while waiting for audio.
func IsDeviceCaptureIdle(err error) bool {
	var remote *speecherr.Error
	return errors.As(err, &remote) && remote.Provider == perceptionProvider &&
		remote.Code == speecherr.CodeTimeout && remote.RemoteCode == "45000081"
}

// RecognitionSignals filters candidates before observing the first accepted
// recognition and final on the ASR receiver. Callbacks must return promptly.
type RecognitionSignals struct {
	Accept func(string) bool
	Speech func()
	Final  func()
}

// RecognizeDeviceOpus reuses the pinned speech runtime for the hardware demo.
// In automatic and realtime modes, Final signals the first nonempty provider-final utterance;
// the source then ends input cleanly before CloseSend. It is a segmentation
// heuristic, not a guarantee that the human has finished a multi-part thought.
func (u *VoiceUsecase) RecognizeDeviceOpus(ctx context.Context, source OpusPageSource, signals RecognitionSignals) (SpeechRecognition, error) {
	if ctx == nil || source == nil || u == nil {
		return SpeechRecognition{}, apperr.NewBadRequest("invalid device ASR input")
	}
	snapshot, release, err := u.Snapshot(ctx)
	if err != nil {
		return SpeechRecognition{}, err
	}
	defer release()
	return snapshot.recognizeDeviceOpus(ctx, source, signals)
}

func (u *VoiceUsecase) recognizeDeviceOpus(ctx context.Context, source OpusPageSource, signals RecognitionSignals) (SpeechRecognition, error) {
	if err := u.ASRConfigurationError(); err != nil {
		return SpeechRecognition{}, err
	}
	capable, ok := u.recognizer.(asr.CapabilityProvider)
	if !u.SupportsLiveOpus() || !ok || capable.Capabilities().Provider != perceptionProvider {
		return SpeechRecognition{}, apperr.NewBadRequest("device demo requires Volcengine Opus ASR")
	}
	options := recognitionOptions(u.recognizer)
	if signals.Final != nil {
		native, isNative := options.Provider.(volcasr.Options)
		if !isNative {
			native = volcasr.Options{}
		}
		window, secondPass := 700*time.Millisecond, true
		native.EndWindowSize = &window
		native.EnableNonStream = &secondPass
		options.Provider = native
	}
	runCtx, cancel := context.WithTimeout(ctx, voiceTimeout)
	defer cancel()
	format := audio.Format{Encoding: audio.EncodingOpus, SampleRate: 16000, Channels: 1}
	return u.recognizeOpusSource(runCtx, cancel, format, options, source, signals)
}
