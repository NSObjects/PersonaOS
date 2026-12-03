package devicehttp

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	ttsMessage         = "tts"
	sttMessage         = "stt"
	deviceStartState   = "start"
	deviceStopState    = "stop"
	playbackFrame      = xiaozhi.PlaybackFrameDuration * time.Millisecond
	playbackLead       = 60 * time.Millisecond
	playbackTail       = 120 * time.Millisecond
	deviceWriteTimeout = time.Second
)

type deviceReply func(context.Context, agent.ChatInput, func(audio.Chunk) error) (agent.ChatOutput, error)

type deviceEvent struct {
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	State     string `json:"state,omitempty"`
	Text      string `json:"text,omitempty"`
}

func (s *deviceCaptureSession) writeEvent(event deviceEvent) error {
	event.SessionID = s.sessionID
	if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
		return err
	}
	return s.conn.WriteJSON(event)
}

func (s *deviceCaptureSession) sendEvent(turn *xiaozhi.Turn, event deviceEvent) error {
	return s.turns.Emit(turn, func() error { return s.writeEvent(event) })
}

func (s *deviceCaptureSession) playReply(ctx context.Context, turn *xiaozhi.Turn, result agent.SpeechRecognition, trace *deviceTurnTrace) error {
	var history []agent.Message
	if err := s.turns.Emit(turn, func() error {
		history = slices.Clone(s.history)
		return s.writeEvent(deviceEvent{Type: sttMessage, Text: result.Text})
	}); err != nil {
		return err
	}
	var playback xiaozhi.Playback
	var nextPacket time.Time
	out, err := s.reply(ctx, agent.ChatInput{
		DeviceTypeID: s.deviceTypeID,
		SessionID:    s.sessionID,
		Message:      result.Text,
		History:      history,
		Perception:   result.Perception,
	}, func(chunk audio.Chunk) error {
		if chunk.Format.Encoding != audio.EncodingOpus || chunk.Format.Channels != 1 {
			return xiaozhi.ErrInvalidPlayback
		}
		return playback.Write(chunk.Data, func(packet []byte) error {
			if err := s.sendPacket(turn, &nextPacket, packet); err != nil {
				return err
			}
			trace.packet()
			return nil
		})
	})
	if err != nil {
		return err
	}
	if err := playback.Finish(); err != nil {
		return err
	}
	if err := waitPlayback(turn.Context(), time.Until(nextPacket)+playbackTail); err != nil {
		return err
	}
	return s.turns.FinishWith(turn, func() error {
		err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState})
		if err != nil {
			closeDeviceSocket(s.conn, websocket.CloseInternalServerErr, "device playback completion failed")
			return err
		}
		s.history = agent.AppendRecentExchange(s.history, result.Text, out.Reply)
		return nil
	})
}

func (s *deviceCaptureSession) sendPacket(turn *xiaozhi.Turn, next *time.Time, packet []byte) error {
	if next.IsZero() {
		if err := s.sendEvent(turn, deviceEvent{Type: ttsMessage, State: deviceStartState}); err != nil {
			return err
		}
		*next = time.Now().Add(playbackLead)
	}
	if err := waitPlayback(turn.Context(), time.Until(*next)); err != nil {
		return err
	}
	err := s.turns.Emit(turn, func() error {
		if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
			return err
		}
		return s.conn.WriteMessage(websocket.BinaryMessage, packet)
	})
	*next = time.Now().Add(playbackFrame)
	return err
}

func waitPlayback(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// A failed reply cannot leave the firmware waiting forever. Ignore stale
// failures from an already canceled generation.
func (s *deviceCaptureSession) failReply(turn *xiaozhi.Turn, cause error) {
	if errors.Is(cause, context.Canceled) && !s.turns.IsActive(turn) {
		return
	}
	s.complete(turn, agent.SpeechRecognition{}, cause)
}
