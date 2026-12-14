package devicehttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const simulatedTranscript = "识别完成"

func TestDeviceCaptureModes(t *testing.T) {
	for _, mode := range []xiaozhi.ListeningMode{xiaozhi.ModeManual, xiaozhi.ModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			conn := captureTestConn(t, simulateRecognition)
			sid := readFirmwareHello(t, conn)
			sendCaptureControl(t, conn, sid, deviceStartState, mode)
			if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
				t.Fatal(err)
			}
			if mode == xiaozhi.ModeManual {
				sendCaptureControl(t, conn, sid, deviceStopState, "")
			}
			var reply struct {
				SessionID string `json:"session_id"`
				Type      string `json:"type"`
				Text      string `json:"text"`
			}
			if err := conn.ReadJSON(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.SessionID != sid || reply.Type != sttMessage || reply.Text != simulatedTranscript {
				t.Fatalf("unexpected recognition message: %+v", reply)
			}
			// Without a reply runtime the turn still ends with tts/stop so the
			// firmware stops waiting; the socket stays up for the next turn.
			assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
		})
	}
}

func TestDeviceCaptureBuffersAudioDuringASRStartup(t *testing.T) {
	const packetsDuringStartup = 26 // 1.56 seconds of hardware audio.
	providerReady := make(chan struct{})
	conn := captureTestConn(t, func(ctx context.Context, source agent.OpusPageSource, _ agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		select {
		case <-providerReady:
		case <-ctx.Done():
			return agent.SpeechRecognition{}, ctx.Err()
		}
		var packets int
		err := source(ctx, func(page []byte) error {
			if bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
				packets++
			}
			return nil
		})
		if err != nil {
			return agent.SpeechRecognition{}, err
		}
		if packets != packetsDuringStartup {
			return agent.SpeechRecognition{}, fmt.Errorf("buffered audio packets: got %d, want %d", packets, packetsDuringStartup)
		}
		return agent.SpeechRecognition{Text: simulatedTranscript}, nil
	})
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
	for range packetsDuringStartup {
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
			t.Fatalf("send audio before ASR is ready: %v", err)
		}
	}
	sendCaptureControl(t, conn, sid, deviceStopState, "")
	// A pong proves the reader processed the preceding capture while ASR was still opening.
	conn.SetPongHandler(func(string) error {
		close(providerReady)
		return nil
	})
	if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
		t.Fatalf("ping capture socket: %v", err)
	}
	var reply deviceEvent
	if err := conn.ReadJSON(&reply); err != nil {
		t.Fatalf("read recognition after ASR startup: got %v, want %s", err, simulatedTranscript)
	}
	if reply.Type != sttMessage || reply.Text != simulatedTranscript {
		t.Fatalf("recognition: got %+v, want %s with %q", reply, sttMessage, simulatedTranscript)
	}
}

func simulateRecognition(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
	var header, packet, eos bool
	err := source(ctx, func(data []byte) error {
		switch {
		case bytes.Contains(data, []byte("OpusHead")):
			header = bytes.Contains(data, []byte("OpusTags"))
		case bytes.HasSuffix(data, []byte{0x18, 1, 2}):
			packet = true
			if signals.Speech != nil {
				signals.Speech()
			}
			if signals.Final != nil {
				signals.Final()
			}
		case len(data) == 27 && data[5]&4 != 0:
			eos = true
		}
		return nil
	})
	if err != nil {
		return agent.SpeechRecognition{}, err
	}
	if !header || !packet || !eos {
		return agent.SpeechRecognition{}, errors.New("incomplete Ogg stream")
	}
	return agent.SpeechRecognition{Text: simulatedTranscript}, nil
}

func sendCaptureControl(t *testing.T, conn *websocket.Conn, sid, state string, mode xiaozhi.ListeningMode) {
	t.Helper()
	msg := map[string]string{"session_id": sid, "type": "listen", "state": state}
	if mode != "" {
		msg["mode"] = string(mode)
	}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
}

func captureTestConn(t *testing.T, recognize deviceRecognizer) *websocket.Conn {
	t.Helper()
	return deviceTestConn(t, recognize, nil)
}

func deviceTestConn(t *testing.T, recognize deviceRecognizer, reply deviceReply) *websocket.Conn {
	t.Helper()
	conn, _ := connectedTestDevice(t, recognize, reply)
	return conn
}

func connectedTestDevice(t *testing.T, recognize deviceRecognizer, reply deviceReply) (*websocket.Conn, *SocketHandler) {
	t.Helper()
	dial, handler := newTestDeviceDialer(t, recognize, reply)
	return dial(), handler
}

const captureTestDeviceID = 7

func newTestDeviceDialer(t *testing.T, recognize deviceRecognizer, reply deviceReply) (func() *websocket.Conn, *SocketHandler) {
	t.Helper()
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	device := domain.Instance{ID: captureTestDeviceID, MAC: "aa:bb:cc:00:11:22", DeviceTypeID: 2, Enabled: true, TokenHash: hash}
	handler := NewSocket(func(_ context.Context, mac, secret string) (domain.Instance, error) {
		if mac != device.MAC || secret != token {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return device, nil
	}, func(context.Context, int64) error { return nil }).WithRecognition(recognize).WithReply(reply)
	e := echo.New()
	RegisterSocket(e.Group("/api"), handler)
	server := httptest.NewServer(e)
	t.Cleanup(server.Close)
	headers := make(http.Header)
	headers.Set(deviceIDHeader, device.MAC)
	headers.Set("Client-Id", "capture-test")
	headers.Set("Protocol-Version", "1")
	headers.Set("Authorization", "Bearer "+token)
	return func() *websocket.Conn {
		return dialTestDevice(t, server.URL, headers)
	}, handler
}

func dialTestDevice(t *testing.T, url string, headers http.Header) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	conn, response, err := dialer.Dial("ws"+strings.TrimPrefix(url, "http")+deviceSocketPath, headers)
	if err != nil {
		if response != nil {
			if closeErr := response.Body.Close(); closeErr != nil {
				t.Logf("close failed upgrade body: %v", closeErr)
			}
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Logf("close capture test socket: %v", err)
		}
	})
	return conn
}

func TestCaptureEndpointIsIdempotent(t *testing.T) {
	input := newCaptureInput()
	input.enqueue([]byte{0x18, 1, 2})
	input.enqueue([]byte{0x18, 1, 2})
	packets := 0
	eos := false
	err := input.sendPages(t.Context(), func(page []byte) error {
		if bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
			packets++
			input.endpoint()
			input.endpoint()
		}
		if len(page) == 27 && page[5]&4 != 0 {
			eos = true
		}
		return nil
	})
	input.enqueue([]byte{0x18, 1, 2})
	input.end()
	if err != nil || packets != 1 || !eos || input.count != 2 {
		t.Fatalf("endpoint: packets=%d eos=%t accepted=%d err=%v", packets, eos, input.count, err)
	}
}

func TestCaptureSourceCancellation(t *testing.T) {
	input := newCaptureInput()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := input.sendPages(ctx, func([]byte) error {
		t.Error("canceled capture wrote a page")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled source returned %v", err)
	}
}

func TestCaptureCancellationDoesNotSendQueuedAudioOrEOS(t *testing.T) {
	input := newCaptureInput()
	input.enqueue([]byte{0x18, 1, 2})
	input.enqueue([]byte{0x18, 1, 2})
	input.end()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pages := 0
	err := input.sendPages(ctx, func([]byte) error {
		pages++
		if pages == 2 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || pages != 2 {
		t.Fatalf("canceled capture: pages=%d err=%v, want only header and first audio", pages, err)
	}
}

func TestCaptureManualStopDrainsQueuedAudioBeforeEOS(t *testing.T) {
	input := newCaptureInput()
	for range 3 {
		input.enqueue([]byte{0x18, 1, 2})
	}
	input.end()
	packets := 0
	eos := false
	err := input.sendPages(t.Context(), func(page []byte) error {
		if eos {
			t.Error("unexpected page after EOS")
		}
		if bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
			packets++
		}
		if len(page) == 27 && page[5]&4 != 0 {
			eos = true
		}
		return nil
	})
	if err != nil || packets != 3 || !eos {
		t.Fatalf("manual stop: packets=%d eos=%t err=%v", packets, eos, err)
	}
}

func TestDeviceDisconnectCancelsActiveRecognition(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)
	conn, handler := connectedTestDevice(t, func(ctx context.Context, _ agent.OpusPageSource, _ agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return agent.SpeechRecognition{}, ctx.Err()
	}, nil)
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("recognition did not start")
	}
	handler.Disconnect(7)
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("recognition cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("recognition did not stop")
	}
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("revoked socket remains open")
	}
}
