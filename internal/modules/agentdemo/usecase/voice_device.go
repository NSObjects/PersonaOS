package usecase

import (
	"context"
	"time"

	"github.com/NSObjects/go-speech/asr"
	volcasr "github.com/NSObjects/go-speech/asr/providers/volcengine"
	"github.com/NSObjects/go-speech/audio"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// OpusPageSource writes an already paced, complete Ogg Opus stream including
// headers and EOS. It must stop when ctx is canceled and propagate send errors.
type OpusPageSource func(ctx context.Context, send func([]byte) error) error

// RecognizeDeviceOpus reuses the pinned speech runtime for the hardware demo.
// In auto mode, onFinal signals the first nonempty provider-final utterance;
// the source then ends input cleanly before CloseSend. It is a segmentation
// heuristic, not a guarantee that the human has finished a multi-part thought.
func (u *VoiceUsecase) RecognizeDeviceOpus(ctx context.Context, source OpusPageSource, onFinal func()) (SpeechRecognition, error) {
	if ctx == nil || source == nil || u == nil {
		return SpeechRecognition{}, apperr.NewBadRequest("invalid device ASR input")
	}
	if err := u.ASRConfigurationError(); err != nil {
		return SpeechRecognition{}, err
	}
	capable, ok := u.recognizer.(asr.CapabilityProvider)
	if !u.SupportsLiveOpus() || !ok || capable.Capabilities().Provider != perceptionProvider {
		return SpeechRecognition{}, apperr.NewBadRequest("device demo requires Volcengine Opus ASR")
	}
	options := recognitionOptions(u.recognizer)
	if onFinal != nil {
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
	stage := startExecutionStage(runCtx, "asr", "Device Opus ASR", "Volcengine streaming Ogg Opus; 16000Hz; mono")
	result, err := u.recognizeStreamObserved(runCtx, cancel, format, options, func(stream asr.Stream) error {
		if err := source(runCtx, func(page []byte) error { return stream.Send(runCtx, page) }); err != nil {
			return err
		}
		return stream.CloseSend(runCtx)
	}, onFinal, true)
	stage.finish(result.Text, err)
	return result, err
}
