package devicehttp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	ttsMessage       = "tts"
	sttMessage       = "stt"
	deviceStartState = "start"
	deviceStopState  = "stop"
	playbackFrame    = xiaozhi.PlaybackFrameDuration * time.Millisecond
	// The firmware can have two decoded frames queued, one frame being decoded,
	// and one frame currently sent to the codec when the last network packet
	// arrives. Keep two additional frame intervals after that drain window.
	playbackTail  = 6 * playbackFrame
	playbackQueue = 8
	// Experimental lead baseline: two frames including the next packet.
	// This is an estimated playout clock, not device buffer feedback.
	playbackBuffer = 2
	// Provider gaps shorter than two frames are normal encode cadence, not starvation.
	playbackStarveGap  = 2 * playbackFrame
	deviceWriteTimeout = time.Second
	deviceReplyIdle    = 45 * time.Second
)

type deviceReply func(context.Context, agent.ChatInput, func(audio.Chunk) error) (agent.ChatOutput, error)

type deviceEvent struct {
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	State     string `json:"state,omitempty"`
	Text      string `json:"text,omitempty"`
	Emotion   string `json:"emotion,omitempty"`
}

func (s *deviceCaptureSession) writeEvent(event deviceEvent) error {
	event.SessionID = s.sessionID
	return s.writeJSON(event)
}

// writeJSON is the shared bounded writer for events, MCP and session controls.
func (s *deviceCaptureSession) writeJSON(message any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
		return err
	}
	return s.conn.WriteJSON(message)
}

func (s *deviceCaptureSession) sendEvent(turn *xiaozhi.Turn, event deviceEvent) error {
	return s.turns.Emit(turn, func() error { return s.writeEvent(event) })
}

func (s *deviceCaptureSession) deliverReply(turn *xiaozhi.Turn) error {
	return s.finishReply(turn)
}

// finishReply is the single terminal write path for success and failure.
// Gorilla does not support continuing writes after a failed write deadline.
// Close only inside the current generation's fence; a stale completion must
// never close a socket that is now serving another turn.
func (s *deviceCaptureSession) finishReply(turn *xiaozhi.Turn) error {
	return s.turns.FinishWith(turn, func() error {
		err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState})
		if err != nil {
			closeSocket(s.conn)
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
	streamCtx, progress, stop := watchReplyIdle(replyCtx, deviceReplyIdle)
	streamCtx = agent.WithDeviceReplyProgress(streamCtx, func() error {
		if err := s.refreshReplyReadDeadline(turn); err != nil {
			return err
		}
		progress()
		return nil
	})
	packets := make(chan []byte, playbackQueue)
	done := make(chan deviceReplyResult, 1)
	echo := &realtimePlayback{turn: turn.Number()}
	defer echo.end()
	// Start before the first spoken text is submitted. The packet path also
	// uses this hook for producers that supply PCM without a TTS text stream.
	start := sync.OnceValue(func() error {
		return s.sendEvent(turn, deviceEvent{Type: ttsMessage, State: deviceStartState})
	})
	streamCtx = agent.WithSpeechStart(streamCtx, start)
	streamCtx = agent.WithSpokenTextObserver(streamCtx, echo.appendText)
	if s.readView != nil {
		streamCtx = agent.WithDeviceView(streamCtx, s.readView)
	}
	streamCtx = agent.WithDeviceSkillResolver(streamCtx, s.skillResolver(turn))
	streamCtx = agent.WithDeviceActionHistory(streamCtx, s.recentDeviceActions(turn))
	// The reply worker owns the provider and Opus encoder. The caller owns playback,
	// cancels both on a transport failure and joins the worker before returning.
	go s.queueDeviceReply(streamCtx, in, packets, done)

	end, err := s.playDevicePackets(replyCtx, turn, packets, trace, progress, echo, start)
	if err != nil {
		cancel()
	}
	result := <-done
	trace.activity = result.activity
	stop()
	if err != nil {
		return agent.ChatOutput{}, err
	}
	if result.err != nil && errors.Is(context.Cause(streamCtx), errDeviceReplyIdle) {
		result.err = errDeviceReplyIdle
	}
	// A provider failure can happen after complete Opus packets have already
	// reached the device. Let those packets drain before the caller ends the turn.
	if end.IsZero() {
		if result.err != nil {
			return agent.ChatOutput{}, result.err
		}
	} else if err := waitPlayback(ctx, time.Until(end)+playbackTail); err != nil {
		return agent.ChatOutput{}, err
	}
	if result.err != nil {
		return agent.ChatOutput{}, result.err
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

func (s *deviceCaptureSession) playDevicePackets(ctx context.Context, turn *xiaozhi.Turn, packets <-chan []byte, trace *deviceTurnTrace, progress func(), echo *realtimePlayback, start func() error) (time.Time, error) {
	var end time.Time
	var renewReadDeadline time.Time
	for {
		readStart := time.Now()
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case packet, ok := <-packets:
			if !ok {
				return end, ctx.Err()
			}
			sourceWait := time.Since(readStart)
			if end.IsZero() {
				if err := start(); err != nil {
					return time.Time{}, err
				}
				if err := s.publishPlayback(turn, echo); err != nil {
					return time.Time{}, err
				}
			} else {
				trace.starve(sourceWait)
				if err := waitPlayback(ctx, time.Until(nextPlaybackDeadline(end))); err != nil {
					return time.Time{}, err
				}
			}
			writeStart := time.Now()
			if writeStart.After(renewReadDeadline) {
				if err := s.refreshReplyReadDeadline(turn); err != nil {
					return time.Time{}, err
				}
				renewReadDeadline = writeStart.Add(deviceSocketIdleTimeout / 2)
			}
			if err := s.sendPacket(turn, packet); err != nil {
				return time.Time{}, err
			}
			now := time.Now()
			progress()
			trace.packet(now, end, sourceWait, now.Sub(writeStart))
			end = playbackEndAfterPacket(end, now)
		}
	}
}

// Publish the echo state under the same generation fence as the audio.
// A canceled worker cannot restore stale state
// after resetRealtime or overwrite a later turn's playback.
func (s *deviceCaptureSession) publishPlayback(turn *xiaozhi.Turn, echo *realtimePlayback) error {
	return s.turns.Emit(turn, func() error {
		s.realtime.playback.Store(echo)
		return nil
	})
}

// nextPlaybackDeadline includes the next packet in the estimated lead bound.
// After a source pause, this permits at most a bounded recovery burst.
func nextPlaybackDeadline(end time.Time) time.Time {
	return end.Add(-(playbackBuffer - 1) * playbackFrame)
}

func playbackEndAfterPacket(end, sentAt time.Time) time.Time {
	if sentAt.After(end) {
		end = sentAt
	}
	return end.Add(playbackFrame)
}

// A late model or TTS progress callback must not extend the connection's
// read deadline after its generation has been canceled or replaced.
func (s *deviceCaptureSession) refreshReplyReadDeadline(turn *xiaozhi.Turn) error {
	return s.turns.Emit(turn, func() error {
		// A negotiated V2 session is kept alive exclusively by the device's
		// heartbeat; model/TTS progress must not hide a dead device.
		if s.heartbeat != nil {
			return nil
		}
		return s.conn.NetConn().SetReadDeadline(time.Now().Add(deviceSocketIdleTimeout))
	})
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
	// End the turn with tts/stop instead of closing the socket: the firmware
	// plays out already queued audio, returns to listening and keeps the
	// connection, so the next wake word continues the same conversation.
	// Authorization failures close via complete; an unsuccessful terminal
	// write also closes the unusable socket within the current turn fence.
	// Release the turn under the same lock as its terminal event. A new
	// listen/start received immediately after stop must not be discarded.
	if err := s.finishReply(turn); err != nil {
		log.Debug().Err(err).Msg("fail device turn")
	}
}
