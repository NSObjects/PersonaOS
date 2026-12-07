package usecase

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// SupportsLiveOpus reports whether the configured recognizer accepts Ogg Opus.
func (u *VoiceUsecase) SupportsLiveOpus() bool {
	return u != nil && u.recognizer != nil && u.asrFormat.Encoding == audio.EncodingOpus
}

// RecognizeLiveOpus reads a continuous Ogg stream from an already paced source.
// The SDK receives each complete page immediately, not after the input ends.
// The transport owns the reader and must enforce an input read deadline.
func (u *VoiceUsecase) RecognizeLiveOpus(ctx context.Context, input io.Reader) (string, error) {
	result, err := u.RecognizeLiveOpusDetailed(ctx, input)
	return result.Text, err
}

// RecognizeLiveOpusDetailed includes optional ASR perception metadata.
func (u *VoiceUsecase) RecognizeLiveOpusDetailed(ctx context.Context, input io.Reader) (SpeechRecognition, error) {
	return u.recognizeLiveOpus(ctx, input, nil)
}

func (u *VoiceUsecase) recognizeLiveOpus(ctx context.Context, input io.Reader, interrupt func()) (SpeechRecognition, error) {
	if !u.SupportsLiveOpus() || ctx == nil || input == nil {
		return SpeechRecognition{}, apperr.NewBadRequest("live Ogg Opus ASR is unavailable")
	}
	runCtx, cancel := context.WithTimeout(ctx, voiceTimeout)
	defer cancel()
	if interrupt != nil {
		defer stopLiveInputOnCancel(runCtx, interrupt)()
	}
	pages := &liveOggReader{input: input}
	first, err := pages.next()
	if runCtx.Err() != nil {
		return SpeechRecognition{}, runCtx.Err()
	}
	if err != nil {
		return SpeechRecognition{}, apperr.NewBadRequest("missing or invalid OpusHead")
	}
	format, err := opusPageFormat(first)
	if err != nil {
		return SpeechRecognition{}, err
	}
	if u.asrFormat.SampleRate != 0 {
		format.SampleRate = u.asrFormat.SampleRate
	}
	text, err := u.recognizeOpusSource(runCtx, cancel, format, recognitionOptions(u.recognizer), func(ctx context.Context, send func([]byte) error) error {
		return sendLiveOgg(ctx, send, pages, first)
	}, RecognitionSignals{})
	var empty *asrNoSpeechError
	if errors.As(err, &empty) {
		empty.diagnostics.OggBytes = pages.total
		empty.diagnostics.OggPages = pages.count
		empty.diagnostics.OpusGranuleMS = pages.maxGranule / 48
	}
	return text, err
}

// Wait for the cancellation callback if it already started. This avoids
// touching a transport reader after its handler has returned.
func stopLiveInputOnCancel(ctx context.Context, interrupt func()) func() {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		interrupt()
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}

type liveOggReader struct {
	input      io.Reader
	total      int
	count      int
	maxGranule uint64
}

func (r *liveOggReader) next() ([]byte, error) {
	header := make([]byte, 27)
	if _, err := io.ReadFull(r.input, header); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, apperr.WrapBadRequest(err, "truncated Ogg page header")
	}
	if !bytes.HasPrefix(header, []byte("OggS")) || header[4] != 0 {
		return nil, apperr.NewBadRequest("invalid Ogg page header")
	}
	segments := make([]byte, int(header[26]))
	if _, err := io.ReadFull(r.input, segments); err != nil {
		return nil, apperr.WrapBadRequest(err, "truncated Ogg page segments")
	}
	bodyLen := 0
	for _, n := range segments {
		bodyLen += int(n)
	}
	length := len(header) + len(segments) + bodyLen
	granule := binary.LittleEndian.Uint64(header[6:14])
	if length > maxVoiceOpusBytes-r.total || r.count >= 2000 ||
		(granule != ^uint64(0) && granule > maxOpusDurationSamples) {
		return nil, apperr.NewBadRequest("excessive Ogg Opus stream")
	}
	page := make([]byte, length)
	copy(page, header)
	copy(page[len(header):], segments)
	if _, err := io.ReadFull(r.input, page[len(header)+len(segments):]); err != nil {
		return nil, apperr.WrapBadRequest(err, "truncated Ogg page body")
	}
	r.total += length
	r.count++
	if granule != ^uint64(0) && granule > r.maxGranule {
		r.maxGranule = granule
	}
	return page, nil
}

func sendLiveOgg(ctx context.Context, send func([]byte) error, pages *liveOggReader, first []byte) error {
	if err := send(first); err != nil {
		return fmt.Errorf("send live OpusHead: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := pages.next()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if err := send(page); err != nil {
			return fmt.Errorf("send live Opus page: %w", err)
		}
	}
	if pages.count < 3 {
		return apperr.NewBadRequest("missing Opus audio pages")
	}
	return nil
}

// OpusPageSource delivers an already paced Ogg Opus stream. The source
// must propagate send errors and stop when its context is canceled.
type OpusPageSource func(ctx context.Context, send func([]byte) error) error

// recognizeOpusSource is the common live ASR execution path. The transport
// supplies container bytes and endpoint signals, not a provider stream.
func (u *VoiceUsecase) recognizeOpusSource(ctx context.Context, cancel context.CancelFunc, format audio.Format, options asr.Options, source OpusPageSource, signals RecognitionSignals) (SpeechRecognition, error) {
	detail := fmt.Sprintf("Ogg Opus; %dHz; %d channel(s)", format.SampleRate, format.Channels)
	if caps, ok := u.recognizer.(asr.CapabilityProvider); ok {
		detail = caps.Capabilities().Provider + "; " + detail
	}
	stage := startExecutionStage(ctx, "asr", "Live Opus ASR", detail)
	result, err := u.recognizeStreamObserved(ctx, cancel, format, options, func(stream asr.Stream) error {
		if err := source(ctx, func(page []byte) error { return stream.Send(ctx, page) }); err != nil {
			return err
		}
		return stream.CloseSend(ctx)
	}, signals, true)
	stage.finish(result.Text, err)
	return result, err
}
