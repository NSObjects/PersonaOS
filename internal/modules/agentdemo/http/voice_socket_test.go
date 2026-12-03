package agentdemohttp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/speecherr"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

const (
	socketTestOggMagic     = "OggS"
	socketTestPath         = "/api/demo/asr/live"
	socketTestOriginHeader = "Origin"
	socketTestTranscript   = "你好呀"
	socketTestEmotion      = "happy"
)

func TestLiveASRRejectsCrossOrigin(t *testing.T) {
	request := httptest.NewRequest("GET", "http://demo.local/api/demo/asr/live?format=ogg", nil)
	request.Header.Set(socketTestOriginHeader, "http://other.local")
	if liveASROrigin(request) {
		t.Fatal("cross-origin WebSocket accepted")
	}
}

func TestLiveASRReportsBatchBeforeCapture(t *testing.T) {
	e := echo.New()
	h := NewVoiceHandler(nil)
	e.GET(socketTestPath, h.LiveASR)
	server := httptest.NewServer(e)
	defer server.Close()
	header := map[string][]string{socketTestOriginHeader: {server.URL}}
	conn, response, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1)+socketTestPath+"?format=ogg", header)
	if err != nil {
		t.Fatalf("dial live ASR: %v, response=%v", err, response)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	var event asrSocketEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != "batch" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
}

type socketRecognizer struct {
	stream *socketRecognitionStream
}

func (s socketRecognizer) OpenStream(context.Context, asr.Config) (asr.Stream, error) {
	return s.stream, nil
}

type socketRecognitionStream struct {
	sent      chan struct{}
	end       chan struct{}
	final     bool
	utterance *asr.Utterance
}

func (s *socketRecognitionStream) Send(ctx context.Context, _ []byte) error {
	select {
	case s.sent <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *socketRecognitionStream) CloseSend(context.Context) error {
	close(s.end)
	return nil
}

func (s *socketRecognitionStream) Recv(ctx context.Context) (asr.Event, error) {
	select {
	case <-s.end:
		if !s.final {
			s.final = true
			return asr.Event{Type: asr.EventFinal, Text: socketTestTranscript, Utterance: s.utterance}, nil
		}
		return asr.Event{}, io.EOF
	case <-ctx.Done():
		return asr.Event{}, ctx.Err()
	}
}

func (s *socketRecognitionStream) Close() error { return nil }

func socketOggPage(data []byte, granule uint64) []byte {
	page := make([]byte, 28+len(data))
	copy(page, socketTestOggMagic)
	binary.LittleEndian.PutUint64(page[6:14], granule)
	page[26], page[27] = 1, byte(len(data))
	copy(page[28:], data)
	return page
}

func TestLiveASRForwardsBeforeEnd(t *testing.T) {
	stream := &socketRecognitionStream{
		sent: make(chan struct{}), end: make(chan struct{}),
		utterance: &asr.Utterance{Emotion: socketTestEmotion},
	}
	voice := usecase.NewVoiceUsecase(nil, socketRecognizer{stream: stream}, nil,
		audio.Format{Encoding: audio.EncodingOpus, Channels: 1})
	e := echo.New()
	e.GET(socketTestPath, NewVoiceHandler(voice).LiveASR)
	server := httptest.NewServer(e)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1)+socketTestPath+"?format=ogg",
		map[string][]string{socketTestOriginHeader: {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var event asrSocketEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != streamEventReady {
		t.Fatalf("ready event=%+v err=%v", event, err)
	}
	for _, data := range socketOpusFixture() {
		if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
			t.Fatal(err)
		}
		select {
		case <-stream.sent:
		case <-time.After(3 * time.Second):
			t.Fatal("ASR did not receive the page before end")
		}
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("end")); err != nil {
		t.Fatal(err)
	}
	if err := conn.ReadJSON(&event); err != nil || event.Type != "done" || event.Text != socketTestTranscript {
		t.Fatalf("final event=%+v err=%v", event, err)
	}
	if len(event.Perception) != 1 || event.Perception[0].Emotion != socketTestEmotion {
		t.Fatalf("WebSocket perception got %+v, want emotion happy", event.Perception)
	}
}

func socketOpusFixture() [][]byte {
	header := make([]byte, 19)
	copy(header, "OpusHead")
	header[8], header[9] = 1, 1
	binary.LittleEndian.PutUint32(header[12:16], 24000)
	return [][]byte{socketOggPage(header, 0), socketOggPage([]byte("OpusTags"), 0), socketOggPage([]byte{1, 2}, 960)}
}

func TestBatchASRReturnsOptionalPerception(t *testing.T) {
	zero := 0.0
	for _, tc := range []struct {
		name      string
		utterance *asr.Utterance
	}{
		{"with perception", &asr.Utterance{Emotion: socketTestEmotion, VolumeDB: &zero}},
		{"without perception", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opus := socketOpusFixture()
			stream := &socketRecognitionStream{
				sent: make(chan struct{}, len(opus)), end: make(chan struct{}), utterance: tc.utterance,
			}
			handler := NewVoiceHandler(usecase.NewVoiceUsecase(nil, socketRecognizer{stream: stream}, nil,
				audio.Format{Encoding: audio.EncodingOpus, Channels: 1}))
			e := echo.New()
			e.POST("/api/demo/asr", handler.ASR)
			request := httptest.NewRequest("POST", "/api/demo/asr", bytes.NewReader(bytes.Join(opus, nil)))
			request.Header.Set(echo.HeaderContentType, "audio/ogg;codecs=opus")
			response := httptest.NewRecorder()
			e.ServeHTTP(response, request)
			var envelope struct {
				Data usecase.SpeechRecognition `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Data.Text != socketTestTranscript {
				t.Fatalf("batch response got %s (error %v), want transcript 你好呀", response.Body, err)
			}
			got := envelope.Data.Perception
			if tc.utterance == nil {
				if len(got) != 0 || bytes.Contains(response.Body.Bytes(), []byte(`"perception"`)) {
					t.Fatalf("batch response got %s, want perception omitted", response.Body)
				}
				return
			}
			if len(got) != 1 || got[0].Emotion != socketTestEmotion || got[0].VolumeDB == nil || *got[0].VolumeDB != zero {
				t.Fatalf("batch response got %s, want emotion happy and volume zero", response.Body)
			}
		})
	}
}

func TestASRFailureKeepsProviderCodeWithoutRawError(t *testing.T) {
	err := fmt.Errorf("open go-speech ASR: %w", &speecherr.Error{
		Code: speecherr.CodeUnauthorized, Provider: "volcengine", Operation: "connect",
		RemoteCode: "45000000", Err: errors.New("Authorization: Bearer secret"),
	})
	detail := usecase.DescribeExecutionFailure(err, "test-request", "recognition")
	if detail.Code != "unauthorized" || detail.Provider != "volcengine" ||
		detail.Operation != "connect" || detail.RemoteCode != "45000000" || detail.RequestID != "test-request" {
		t.Fatalf("unexpected error: %+v", detail)
	}
	raw, marshalErr := json.Marshal(detail)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "Authorization") {
		t.Fatalf("unsafe error envelope: %s", raw)
	}
}

func TestLiveASRReportsConfigurationFailureInsteadOfBatch(t *testing.T) {
	voice := usecase.NewVoiceUsecase(nil, nil, nil, audio.Format{}).WithRuntimeResolver(
		func(context.Context) (usecase.VoiceRuntime, error) {
			return usecase.VoiceRuntime{ASRError: errors.New("invalid provider configuration")}, nil
		},
	)
	snapshot, release, err := voice.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	e := echo.New()
	e.GET(socketTestPath, NewVoiceHandler(snapshot).LiveASR)
	server := httptest.NewServer(e)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1)+socketTestPath+"?format=ogg",
		map[string][]string{socketTestOriginHeader: {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var event asrSocketEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != streamEventError || event.Error == nil ||
		event.Error.Stage != "asr_config" || event.Error.Code != "invalid_argument" || event.Error.RequestID == "" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
}
