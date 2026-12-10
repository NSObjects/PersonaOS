package usecase

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"
)

type canceledASRResultStream struct {
	fakeRecognitionStream
	cancel context.CancelFunc
	eof    bool
	calls  int
}

func (s *canceledASRResultStream) Recv(context.Context) (asr.Event, error) {
	s.calls++
	if s.calls == 2 {
		s.cancel()
		if s.eof {
			return asr.Event{}, io.EOF
		}
	}
	return asr.Event{Type: asr.EventFinal, Text: streamTestMessage}, nil
}

func TestASRRejectsCanceledBufferedResultAndEOF(t *testing.T) {
	for _, eof := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		stream := &canceledASRResultStream{cancel: cancel, eof: eof}
		accepted := 0
		result, err := receiveASRObserved(ctx, stream, RecognitionSignals{
			Accept: func(string) bool {
				accepted++
				return true
			},
		})
		cancel()
		if !errors.Is(err, context.Canceled) || result.text != "" || accepted != 1 || stream.calls != 2 {
			t.Fatalf("eof=%t result=%+v accepted=%d calls=%d err=%v", eof, result, accepted, stream.calls, err)
		}
	}
}

type canceledSynthesisResultStream struct {
	fakeSynthesisStream
	cancel context.CancelFunc
	eof    bool
	calls  int
	format audio.Format
}

func (s *canceledSynthesisResultStream) Recv(context.Context) (audio.Chunk, error) {
	s.calls++
	if s.calls == 2 {
		s.cancel()
		if s.eof {
			return audio.Chunk{}, io.EOF
		}
	}
	return audio.Chunk{Data: []byte{1, 2}, Format: s.format}, nil
}

func TestCollectSynthAudioRejectsCanceledBufferedResultAndEOF(t *testing.T) {
	for _, eof := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: deviceReplyRate, Channels: 1}
		stream := &canceledSynthesisResultStream{cancel: cancel, eof: eof, format: format}
		out, err := collectSynthAudio(ctx, stream, format)
		cancel()
		if !errors.Is(err, context.Canceled) || len(out.Data) != 0 || stream.calls != 2 {
			t.Fatalf("eof=%t bytes=%d calls=%d err=%v", eof, len(out.Data), stream.calls, err)
		}
	}
}
