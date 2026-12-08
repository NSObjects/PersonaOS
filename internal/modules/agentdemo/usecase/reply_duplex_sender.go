package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/rs/zerolog/log"
)

// duplexReplySender hands a single opened TTS session to the text sender.
// The first real speech fragment signals needed; no action-only turn waits
// for a session that was never requested.
type duplexReplySender struct {
	needed chan struct{}
	ready  chan struct{}
	done   chan speechReply
	stream tts.DuplexStream
}

func newDuplexReplySender() *duplexReplySender {
	return &duplexReplySender{
		needed: make(chan struct{}, 1),
		ready:  make(chan struct{}),
		done:   make(chan speechReply, 1),
	}
}

func (s *duplexReplySender) await(ctx context.Context) (tts.DuplexStream, error) {
	select {
	case s.needed <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ready:
		return s.stream, nil
	}
}

func (s *duplexReplySender) publish(stream tts.DuplexStream) {
	s.stream = stream
	close(s.ready)
}

func receiveDuplexReply(ctx context.Context, cancel context.CancelFunc, sender *duplexReplySender, stream tts.DuplexStream, format audio.Format, emit func(audio.Chunk) error, start time.Time, detail string) (speechReply, error) {
	openTime := time.Since(start)
	sender.publish(stream)
	defer func() {
		if closeErr := stream.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Msg("close duplex TTS stream")
		}
	}()
	limit := maxVoiceAudioBytes
	if IsDeviceReply(ctx) {
		limit = 0
	}
	firstAudio, receiveErr := receiveObservedReplyAudio(ctx, stream, format, limit, emit, start, detail)
	if receiveErr != nil {
		cancel()
	}
	result := <-sender.done
	logDuplexReplyTiming(result, openTime, firstAudio, time.Since(start))
	return result, replyStreamError(result.err, receiveErr)
}

func openReplyDuplex(ctx context.Context, duplex tts.DuplexSynthesizer, request tts.DuplexRequest, detail string) (tts.DuplexStream, error) {
	stage := startExecutionStage(ctx, "audio", "Open TTS", detail)
	stream, err := duplex.OpenDuplex(ctx, request)
	stage.finish("", err)
	if err != nil {
		return nil, fmt.Errorf("open duplex TTS: %w", err)
	}
	return stream, nil
}
