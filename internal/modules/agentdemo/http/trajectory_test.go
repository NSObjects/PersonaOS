package agentdemohttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/NSObjects/go-speech/audio"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

func TestTrajectoryWritesAudioAndTerminalFrame(t *testing.T) {
	w := httptest.NewRecorder()
	err := writeTrajectory(context.Background(), w, func(_ context.Context, emit func(audio.Chunk) error) (usecase.ChatOutput, error) {
		err := emit(audio.Chunk{Format: audio.Format{Encoding: audio.EncodingOpus}, Data: []byte(socketTestOggMagic)})
		return usecase.ChatOutput{Reply: "hello"}, err
	})
	if err != nil || !w.Flushed || w.Header().Get("Content-Type") != voiceStreamMIME {
		t.Fatalf("headers=%v flushed=%t error=%v", w.Header(), w.Flushed, err)
	}
	decoder := json.NewDecoder(w.Body)
	var first, last trajectoryFrame
	if err := decoder.Decode(&first); err != nil || first.Type != streamEventAudio || string(first.Audio) != socketTestOggMagic {
		t.Fatalf("first=%+v error=%v, want audio", first, err)
	}
	if err := decoder.Decode(&last); err != nil || last.Type != streamEventDone || last.Reply == nil || last.Reply.Reply != "hello" {
		t.Fatalf("last=%+v error=%v, want terminal reply", last, err)
	}
}

func TestTrajectoryTerminalDeliveryFailureReachesTurn(t *testing.T) {
	cause := errors.New("terminal transport write failed")
	var deliveryErr error
	err := runTrajectoryFrames(t.Context(), func(frame trajectoryFrame) error {
		if frame.Type == streamEventDone {
			return cause
		}
		return nil
	}, func(_ context.Context, _ func(audio.Chunk) error, _ func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		out := usecase.ChatOutput{Reply: "hello"}
		deliveryErr = deliver(out)
		return out, deliveryErr
	})
	if !errors.Is(err, cause) || !errors.Is(deliveryErr, cause) {
		t.Fatalf("terminal write=%v turn=%v", err, deliveryErr)
	}
}
