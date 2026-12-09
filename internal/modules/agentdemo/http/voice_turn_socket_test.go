package agentdemohttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

const fullVoiceReply = "完整语音回复"

func TestBrowserVoiceSocketCompletesAndReusesSession(t *testing.T) {
	registry := usecase.NewConversationSessions()
	sessionID := uuid.NewString()
	inputs := make(chan usecase.ChatInput, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := requestctx.WithRoleID(requestctx.WithUserID(r.Context(), 7), 2)
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		upgrader := websocket.Upgrader{CheckOrigin: liveASROrigin}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Log(err)
			}
		}()
		turn, err := registry.BeginVoice(ctx, usecase.ChatInput{SessionID: sessionID, DeviceTypeID: 9})
		if err != nil {
			t.Error(err)
			return
		}
		stream := &socketRecognitionStream{sent: make(chan struct{}, 3), end: make(chan struct{})}
		voice := usecase.NewVoiceUsecase(nil, socketRecognizer{stream: stream}, nil, audio.Format{Encoding: audio.EncodingOpus, Channels: 1})
		serveVoiceTurn(ctx, cancel, conn, turn, "ogg", voice.RecognizeLiveCaptureDetailed, func(_ context.Context, in usecase.ChatInput, emit func(audio.Chunk) error) (usecase.ChatOutput, error) {
			inputs <- in
			err := emit(audio.Chunk{Format: audio.Format{Encoding: audio.EncodingOpus, Channels: 1}, Data: []byte(socketTestOggMagic)})
			return usecase.ChatOutput{Reply: fullVoiceReply}, err
		}, nil)
	}))
	defer server.Close()
	for index := range 2 {
		completeBrowserVoiceSocket(t, server.URL)
		select {
		case in := <-inputs:
			if in.Message != socketTestTranscript || in.SessionID != sessionID || len(in.History) != index*2 {
				t.Fatalf("unexpected voice input or history: %+v", in)
			}
		case <-time.After(time.Second):
			t.Fatal("voice reply did not execute")
		}
	}
}

func completeBrowserVoiceSocket(t *testing.T, baseURL string) {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(baseURL, "http", "ws", 1),
		http.Header{socketTestOriginHeader: {baseURL}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Log(err)
		}
	}()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var frame trajectoryFrame
	if err := conn.ReadJSON(&frame); err != nil || frame.Type != streamEventReady {
		t.Fatalf("ready=%+v err=%v", frame, err)
	}
	for _, page := range socketOpusFixture() {
		if err := conn.WriteMessage(websocket.BinaryMessage, page); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("end")); err != nil {
		t.Fatal(err)
	}
	assertBrowserVoiceFrames(t, conn)
}

func assertBrowserVoiceFrames(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	var recognized, audioReceived bool
	for {
		var frame trajectoryFrame
		if err := conn.ReadJSON(&frame); err != nil {
			if recognized && audioReceived {
				t.Fatal("socket ended without terminal reply")
			}
			t.Fatal(err)
		}
		switch frame.Type {
		case "stt":
			recognized = frame.Text == socketTestTranscript
		case streamEventAudio:
			audioReceived = recognized && string(frame.Audio) == socketTestOggMagic
		case streamEventDone:
			if !audioReceived || frame.Reply == nil || frame.Reply.Reply != fullVoiceReply {
				t.Fatalf("invalid terminal frame: %+v", frame)
			}
			// The server finishes the turn and closes its one-turn socket.
			if _, _, err := conn.ReadMessage(); err == nil {
				t.Fatal("duplicate terminal frame")
			}
			return
		case streamEventError:
			t.Fatalf("unexpected voice failure: %+v", frame.Error)
		}
	}
}
