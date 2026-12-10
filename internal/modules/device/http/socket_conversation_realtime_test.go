package devicehttp

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/speecherr"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestSessionRealtimeEndKeepsDeviceOnline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		count  int
		reason string
	}{
		{name: "idle", err: errRealtimeCaptureElapsed, count: realtimeIdleCaptures, reason: xiaozhi.ConversationReasonIdle},
		{name: "provider failure", err: errors.New("recognizer unavailable"), count: 1, reason: xiaozhi.ConversationReasonRecognition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testRealtimeConversationEnd(t, tc.err, tc.count, tc.reason)
		})
	}
}

func testRealtimeConversationEnd(t *testing.T, captureErr error, count int, reason string) {
	t.Helper()
	captures := make(chan struct{}, count)
	inputs := make(chan agent.ChatInput, 1)
	var calls atomic.Int32
	conn, s := openConversationRuntimeSocket(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if calls.Add(1) <= int32(count) {
			captures <- struct{}{}
			return agent.SpeechRecognition{}, captureErr
		}
		return simulateRecognition(ctx, source, signals)
	}, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		return testReply(ctx, in, emit)
	})
	first := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "realtime-first", "").ConversationID
	sendCaptureControl(t, conn, conversationRuntimeSession, deviceStartState, xiaozhi.ModeRealtime)
	for range count {
		sendRealtimePacket(t, conn)
		select {
		case <-captures:
		case <-time.After(time.Second):
			t.Fatal("realtime capture did not start")
		}
		// Wait until this capture has applied its final state before the
		// next packet opens another capture window.
		done := make(chan struct{})
		go func() {
			s.workers.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("realtime worker did not finish")
		}
	}
	assertRealtimeEndNotice(t, conn, first, reason)
	// Ignore all voice input until firmware completes the end handshake,
	// while heartbeat still uses the same device session.
	sendTestUtterance(t, conn, conversationRuntimeSession)
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: conversationRuntimeSession, Seq: 1}
	if err := conn.WriteJSON(heartbeat); err != nil {
		t.Fatal(err)
	}
	var ack xiaozhi.SessionControl
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	heartbeat.State = xiaozhi.SessionAck
	if ack != heartbeat || calls.Load() != int32(count) {
		t.Fatalf("idle device opened ASR or failed heartbeat: %+v, calls=%d", ack, calls.Load())
	}
	exchangeConversationControl(t, conn, xiaozhi.SessionEnd, "realtime-end", first)
	second := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "realtime-next", "").ConversationID
	if second == first {
		t.Fatal("ended conversation reused")
	}
	assertConversationReply(t, conn, inputs, second, 0)
}

func assertRealtimeEndNotice(t *testing.T, conn *websocket.Conn, first, reason string) {
	t.Helper()
	var notice xiaozhi.SessionControl
	if err := conn.ReadJSON(&notice); err != nil {
		t.Fatal(err)
	}
	want := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionEndRequested,
		SessionID: conversationRuntimeSession, ConversationID: first, Reason: reason,
	}
	if notice != want {
		t.Fatalf("end request = %+v, want %+v", notice, want)
	}
}

func TestSessionRealtimeRecoversFromTemporaryASRFailure(t *testing.T) {
	failed := make(chan struct{})
	var calls atomic.Int32
	conn, s := openConversationRuntimeSocket(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if calls.Add(1) == 1 {
			close(failed)
			return agent.SpeechRecognition{}, &speecherr.Error{Code: speecherr.CodeUnavailable}
		}
		return simulateRecognition(ctx, source, signals)
	}, testReply)
	exchangeConversationControl(t, conn, xiaozhi.SessionStart, "retry-start", "")
	sendCaptureControl(t, conn, conversationRuntimeSession, deviceStartState, xiaozhi.ModeRealtime)
	sendRealtimePacket(t, conn)
	select {
	case <-failed:
	case <-time.After(time.Second):
		t.Fatal("initial recognition did not start")
	}
	s.workers.Wait()
	s.realtime.mu.Lock()
	retryAt := s.realtime.retryAt
	s.realtime.mu.Unlock()
	if retryAt.IsZero() {
		t.Fatal("temporary failure did not schedule recovery")
	}
	// No new conversation/start or listen/start. The next microphone
	// packet after backoff must open a fresh capture on the same socket.
	timer := time.NewTimer(time.Until(retryAt))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
		t.Fatal("test canceled during backoff")
	}
	sendRealtimePacket(t, conn)
	assertReplyEvent(t, conn, conversationRuntimeSession, sttMessage, "")
	assertReplyEvent(t, conn, conversationRuntimeSession, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, conversationRuntimeSession, ttsMessage, deviceStopState)
	if calls.Load() != 2 {
		t.Fatalf("recognition calls=%d, want two", calls.Load())
	}
}
