package devicehttp

import (
	"context"
	"errors"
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
	playbackPrimeWait  = 180 * time.Millisecond
	playbackPrime      = 2
	playbackBuffer     = 4 // Maximum estimated audio lead, including the next packet.
	playbackQueue      = 8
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
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	event.SessionID = s.sessionID
	if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
		return err
	}
	return s.conn.WriteJSON(event)
}

func (s *deviceCaptureSession) sendEvent(turn *xiaozhi.Turn, event deviceEvent) error {
	return s.turns.Emit(turn, func() error { return s.writeEvent(event) })
}

func (s *deviceCaptureSession) deliverReply(turn *xiaozhi.Turn) error {
	return s.turns.FinishWith(turn, func() error {
		err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState})
		if err != nil {
			closeDeviceSocket(s.conn, websocket.CloseInternalServerErr, "device playback completion failed")
		}
		return err
	})
}

type deviceReplyResult struct {
	out      agent.ChatOutput
	err      error
	activity xiaozhi.PlaybackActivity
}

func (s *deviceCaptureSession) streamDeviceReply(ctx context.Context, turn *xiaozhi.Turn, in agent.ChatInput, trace *deviceTurnTrace) (agent.ChatOutput, error) {
	replyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	packets := make(chan []byte, playbackQueue)
	done := make(chan deviceReplyResult, 1)
	echo := &realtimePlayback{}
	defer echo.end()
	replyCtx = agent.WithSpokenTextObserver(replyCtx, echo.appendText)
	// The reply worker owns the provider and Opus encoder. The caller owns playback,
	// cancels both on a transport failure and joins the worker before returning.
	go s.queueDeviceReply(replyCtx, in, packets, done)

	end, err := s.playDevicePackets(replyCtx, turn, packets, trace, echo)
	if err != nil {
		cancel()
	}
	result := <-done
	trace.activity = result.activity
	if err != nil {
		return agent.ChatOutput{}, err
	}
	if result.err != nil {
		return agent.ChatOutput{}, result.err
	}
	if err := waitPlayback(ctx, time.Until(end)+playbackTail); err != nil {
		return agent.ChatOutput{}, err
	}
	return result.out, nil
}

func (s *deviceCaptureSession) queueDeviceReply(ctx context.Context, in agent.ChatInput, packets chan<- []byte, done chan<- deviceReplyResult) {
	var playback xiaozhi.Playback
	emit := func(packet []byte) error {
		// Prefer cancellation when both the queue and Done are ready.
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case packets <- packet:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	out, err := s.reply(ctx, in, func(chunk audio.Chunk) error {
		if chunk.Format.Encoding != audio.EncodingPCM16LE || chunk.Format.SampleRate != xiaozhi.PlaybackRate || chunk.Format.Channels != 1 {
			return xiaozhi.ErrInvalidPlayback
		}
		return playback.Write(chunk.Data, emit)
	})
	if err == nil {
		err = playback.Finish(emit)
	}
	close(packets)
	done <- deviceReplyResult{out: out, err: err, activity: playback.Activity()}
}

func (s *deviceCaptureSession) playDevicePackets(ctx context.Context, turn *xiaozhi.Turn, packets <-chan []byte, trace *deviceTurnTrace, echo *realtimePlayback) (time.Time, error) {
	prime, err := primeDevicePlayback(ctx, packets)
	if err != nil || len(prime) == 0 {
		return time.Time{}, err
	}
	if err := s.sendEvent(turn, deviceEvent{Type: ttsMessage, State: deviceStartState}); err != nil {
		return time.Time{}, err
	}
	if err := waitPlayback(ctx, playbackLead); err != nil {
		return time.Time{}, err
	}
	s.realtime.playback.Store(echo)

	var end time.Time
	var renewReadDeadline time.Time
	send := func(packet []byte, sourceWait time.Duration) error {
		writeStart := time.Now()
		if writeStart.After(renewReadDeadline) {
			// An active downlink keeps the conversation alive even when the
			// microphone sends no packets. net.Conn permits the reader and
			// playback worker to refresh its deadline concurrently.
			if err := s.conn.NetConn().SetReadDeadline(writeStart.Add(deviceSocketIdleTimeout)); err != nil {
				return err
			}
			renewReadDeadline = writeStart.Add(deviceSocketIdleTimeout / 2)
		}
		if err := s.sendPacket(turn, packet); err != nil {
			return err
		}
		now := time.Now()
		trace.packet(now, end, sourceWait, now.Sub(writeStart))
		end = playbackEndAfterPacket(end, now)
		return nil
	}
	// Firmware starts playing as soon as audio arrives. Seed its decode
	// queue before pacing so Wi-Fi and provider jitter do not drain it.
	for _, packet := range prime {
		if err := send(packet, 0); err != nil {
			return time.Time{}, err
		}
	}
	for {
		readStart := time.Now()
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case packet, ok := <-packets:
			if !ok {
				return end, nil
			}
			now := time.Now()
			sourceWait := now.Sub(readStart)
			if err := waitPlayback(ctx, time.Until(nextPlaybackDeadline(end))); err != nil {
				return time.Time{}, err
			}
			if err := send(packet, sourceWait); err != nil {
				return time.Time{}, err
			}
		}
	}
}

func primeDevicePlayback(ctx context.Context, packets <-chan []byte) ([][]byte, error) {
	var first []byte
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case packet, ok := <-packets:
		if !ok {
			return nil, nil
		}
		first = packet
	}
	prime := make([][]byte, 1, playbackPrime)
	prime[0] = first
	timer := time.NewTimer(playbackPrimeWait)
	defer timer.Stop()
	for len(prime) < playbackPrime {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return prime, nil
		case packet, ok := <-packets:
			if !ok {
				return prime, nil
			}
			prime = append(prime, packet)
		}
	}
	return prime, nil
}

func nextPlaybackDeadline(end time.Time) time.Time {
	// Pace against the estimated end of queued audio, not the last send.
	// After starvation this allows a bounded burst to restore the lead.
	return end.Add(-(playbackBuffer - 1) * playbackFrame)
}

func playbackEndAfterPacket(end, sentAt time.Time) time.Time {
	if sentAt.After(end) {
		end = sentAt
	}
	return end.Add(playbackFrame)
}

func (s *deviceCaptureSession) sendPacket(turn *xiaozhi.Turn, packet []byte) error {
	return s.turns.Emit(turn, func() error {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
			return err
		}
		return s.conn.WriteMessage(websocket.BinaryMessage, packet)
	})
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
