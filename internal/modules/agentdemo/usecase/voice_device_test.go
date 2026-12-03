package usecase

import (
	"context"
	"errors"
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
	stream := &fakeRecognitionStream{events: []asr.Event{
		{Type: asr.EventPartial, Text: "你"},
		{Type: asr.EventFinal, Text: ""},
		{Type: asr.EventFinal, Text: streamTestMessage},
		{Type: asr.EventFinal, Text: "小新"},
	}}
	voice := deviceVoiceForTest(stream)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	final := make(chan struct{})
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
	}, func() { close(final) })
	if err != nil || result.Text != streamTestMessage+"小新" || !stream.ended {
		t.Fatalf("recognition = %+v, closed=%t, err=%v", result, stream.ended, err)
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
	}, nil)
	if !errors.Is(err, providerErr) {
		t.Fatalf("provider cause lost: %v", err)
	}
}
