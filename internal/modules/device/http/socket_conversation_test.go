package devicehttp

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const conversationRuntimeSession = "conversation-runtime-session"

func openConversationRuntimeSocket(t *testing.T, recognize deviceRecognizer, reply deviceReply) (*websocket.Conn, *deviceCaptureSession) {
	t.Helper()
	ready := make(chan *deviceCaptureSession, 1)
	conn := openSessionTestSocket(t, conversationRuntimeSession, func(s *deviceCaptureSession) {
		s.heartbeat = newSessionHeartbeat(time.Now())
		s.conversationState = xiaozhi.NewConversationState(conversationRuntimeSession)
		s.recognize = recognize
		s.reply = reply
		ready <- s
	})
	select {
	case s := <-ready:
		return conn, s
	case <-time.After(time.Second):
		t.Fatal("session fixture not ready")
		return nil, nil
	}
}

func exchangeConversationControl(t *testing.T, conn *websocket.Conn, state, requestID, conversationID string) xiaozhi.SessionControl {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	msg := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: state, SessionID: conversationRuntimeSession,
		RequestID: requestID, ConversationID: conversationID,
	}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	var ack xiaozhi.SessionControl
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	want := xiaozhi.SessionStarted
	if state == xiaozhi.SessionEnd {
		want = xiaozhi.SessionEnded
	}
	if ack.Type != msg.Type || ack.State != want || ack.SessionID != msg.SessionID ||
		ack.RequestID != requestID || ack.ConversationID == "" ||
		(state == xiaozhi.SessionEnd && ack.ConversationID != conversationID) {
		t.Fatalf("unexpected conversation ACK: %+v", ack)
	}
	return ack
}

func TestSessionConversationRuntimeIsolation(t *testing.T) {
	inputs := make(chan agent.ChatInput, 3)
	var captures atomic.Int32
	conn, _ := openConversationRuntimeSocket(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		captures.Add(1)
		return simulateRecognition(ctx, source, signals)
	}, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		return testReply(ctx, in, emit)
	})
	// Unsolicited listen and audio before start cannot open ASR.
	sendTestUtterance(t, conn, conversationRuntimeSession)
	first := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "start-first", "").ConversationID
	assertConversationReply(t, conn, inputs, first, 0)
	assertConversationReply(t, conn, inputs, first, 1)
	exchangeConversationControl(t, conn, xiaozhi.SessionEnd, "end-first", first)
	second := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "start-second", "").ConversationID
	if second == first {
		t.Fatal("conversation ID reused")
	}
	exchangeConversationControl(t, conn, xiaozhi.SessionEnd, "end-old", first)
	assertConversationReply(t, conn, inputs, second, 0)
	if got := captures.Load(); got != 3 {
		t.Fatalf("ASR opened %d times, want 3", got)
	}
}

func assertConversationReply(t *testing.T, conn *websocket.Conn, inputs <-chan agent.ChatInput, id string, turn int) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sendTestUtterance(t, conn, conversationRuntimeSession)
	assertReplyEvent(t, conn, conversationRuntimeSession, sttMessage, "")
	assertReplyEvent(t, conn, conversationRuntimeSession, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, conversationRuntimeSession, ttsMessage, deviceStopState)
	select {
	case in := <-inputs:
		if in.SessionID != id || in.Remember {
			t.Fatalf("unexpected conversation binding: %+v", in)
		}
		assertDeviceHistory(t, in.History, turn)
	case <-time.After(time.Second):
		t.Fatal("missing Agent input")
	}
}

func TestSessionConversationEndFencesLateRecognition(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOld)
	var calls atomic.Int32
	inputs := make(chan agent.ChatInput, 1)
	conn, s := openConversationRuntimeSocket(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if calls.Add(1) != 1 {
			return simulateRecognition(ctx, source, signals)
		}
		close(started)
		<-ctx.Done()
		close(canceled)
		// A provider that ignores cancellation may return a late success.
		<-release
		return agent.SpeechRecognition{Text: "late old speech"}, nil
	}, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		return testReply(ctx, in, emit)
	})
	first := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "start-old", "").ConversationID
	sendCaptureControl(t, conn, conversationRuntimeSession, deviceStartState, xiaozhi.ModeManual)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("old recognition did not start")
	}
	exchangeConversationControl(t, conn, xiaozhi.SessionEnd, "end-old", first)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("end did not cancel recognition")
	}
	second := exchangeConversationControl(t, conn, xiaozhi.SessionStart, "start-new", "").ConversationID
	// The old worker has not returned yet; a new context must still work.
	assertConversationReply(t, conn, inputs, second, 0)
	releaseOld()
	done := make(chan struct{})
	go func() {
		s.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("old recognition worker did not exit")
	}
	// After all old work has exited, the next message must be a heartbeat
	// ACK, not a delayed STT or TTS event from the ended conversation.
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: conversationRuntimeSession, Seq: 1}
	if err := conn.WriteJSON(heartbeat); err != nil {
		t.Fatal(err)
	}
	var ack xiaozhi.SessionControl
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	heartbeat.State = xiaozhi.SessionAck
	if ack != heartbeat {
		t.Fatalf("late output after conversation end: %+v", ack)
	}
}
