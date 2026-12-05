package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"
)

type deviceVolcRecognizer struct {
	*fakeRecognizer
}

func (r deviceVolcRecognizer) Capabilities() asr.Capabilities {
	return asr.Capabilities{Provider: perceptionProvider}
}

func deviceVoiceForTest(stream *fakeRecognitionStream) *VoiceUsecase {
	return NewVoiceUsecase(nil, deviceVolcRecognizer{fakeRecognizer: &fakeRecognizer{stream: stream, want: audio.EncodingOpus}}, nil,
		audio.Format{Encoding: audio.EncodingOpus, SampleRate: 16000, Channels: 1})
}

func TestDeviceOpusAutoSignalsFinalOnce(t *testing.T) {
	const echo = "播报回声"
	stream := &fakeRecognitionStream{events: []asr.Event{
		{Type: asr.EventFinal, Text: ""},
		{Type: asr.EventPartial, Text: echo},
		{Type: asr.EventFinal, Text: echo},
		{Type: asr.EventPartial, Text: "你"},
		{Type: asr.EventFinal, Text: streamTestMessage},
		{Type: asr.EventFinal, Text: "小新"},
	}}
	voice := deviceVoiceForTest(stream)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	final := make(chan struct{})
	var observed []string
	result, err := voice.RecognizeDeviceOpus(ctx, func(ctx context.Context, send func([]byte) error) error {
		if err := send(makeTestOgg()); err != nil {
			return err
		}
		select {
		case <-final:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, RecognitionSignals{
		Accept: func(text string) bool {
			if text != echo {
				return true
			}
			observed = append(observed, "echo")
			return false
		},
		Speech: func() { observed = append(observed, "speech") },
		Final: func() {
			observed = append(observed, "final")
			close(final)
		},
	})
	if err != nil || result.Text != streamTestMessage+"小新" || !stream.ended {
		t.Fatalf("recognition = %+v, closed=%t, err=%v", result, stream.ended, err)
	}
	if got := strings.Join(observed, " "); got != "echo echo speech final" {
		t.Fatalf("ASR recognition callbacks: got %q, want %q", got, "echo echo speech final")
	}
}

func TestDeviceOpusProviderFailureUnblocksInput(t *testing.T) {
	providerErr := errors.New("test ASR receive failure")
	voice := deviceVoiceForTest(&fakeRecognitionStream{recvErr: providerErr})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := voice.RecognizeDeviceOpus(ctx, func(ctx context.Context, _ func([]byte) error) error {
		<-ctx.Done()
		return ctx.Err()
	}, RecognitionSignals{})
	if !errors.Is(err, providerErr) {
		t.Fatalf("provider cause lost: %v", err)
	}
}
