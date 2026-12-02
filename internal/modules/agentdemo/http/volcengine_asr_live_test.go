package agentdemohttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/asr"
	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/voiceconfig"
)

const liveASRSample = "我最喜欢的颜色是紫色。"

// TestVolcengineBrowserASRLive exercises the real browser WS handler, native
// Opus upload and streaming WebM remux, independently of LLM and TTS replies.
// The synthetic fixture uses Aliyun TTS; no user microphone data is stored.
func TestVolcengineBrowserASRLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_VOLC_ASR") != "1" {
		t.Skip("set PERSONAOS_TEST_VOLC_ASR=1 for paid validation")
	}
	t.Setenv("PERSONAOS_ASR_PROVIDER", "volcengine")
	recognizer, err := voiceconfig.NewASRFromEnv()
	if err != nil || recognizer == nil {
		t.Fatalf("ASR construction: %v", err)
	}
	if caps, ok := recognizer.(asr.CapabilityProvider); ok {
		info := caps.Capabilities()
		t.Logf("ASR provider=%s model=%s resource=%s protocol=%s", info.Provider, info.Model, info.ResourceID, info.Protocol)
	}
	fixture := createLiveASRFixture(t)
	voice := usecase.NewVoiceUsecase(nil, recognizer, nil, voiceconfig.ASRInputFormat())
	e := echo.New()
	e.GET(socketTestPath, NewVoiceHandler(voice).LiveASR)
	server := httptest.NewServer(e)
	defer server.Close()
	for _, format := range []string{"ogg", "webm"} {
		t.Run(format, func(t *testing.T) {
			verifyLiveASRCapture(t, server.URL, fixture, format)
		})
	}
}

func createLiveASRFixture(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := voiceconfig.NewTTSFromEnv("aliyun")
	if err != nil {
		t.Fatal(err)
	}
	if closer, ok := client.(io.Closer); ok {
		defer func() {
			if err := closer.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	stream, err := client.SynthesizeStream(ctx, tts.Request{
		Text: liveASRSample, Voice: os.Getenv("DASHSCOPE_TTS_VOICE"),
		Format: audio.Format{Encoding: audio.EncodingOpus, SampleRate: 24000, Channels: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	var data []byte
	for {
		chunk, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, chunk.Data...)
	}
	if len(data) == 0 {
		t.Fatal("empty fixture")
	}
	path := filepath.Join(t.TempDir(), "fixture.ogg")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func verifyLiveASRCapture(t *testing.T, url, fixture, format string) {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(url, "http", "ws", 1)+socketTestPath+"?format="+format,
		map[string][]string{socketTestOriginHeader: {url}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(40 * time.Second)
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	var event asrSocketEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != "ready" {
		t.Fatalf("ready event=%+v err=%v", event, err)
	}
	start := time.Now()
	sendErr := replayLiveCapture(conn, fixture, format)
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatalf("receive ASR result: %v; upload: %v", err, sendErr)
	}
	if event.Error != nil {
		t.Fatalf("provider diagnostic: %+v", *event.Error)
	}
	if sendErr != nil || event.Type != "done" || !strings.Contains(event.Text, "紫色") {
		t.Fatalf("ASR result=%+v upload=%v", event, sendErr)
	}
	if len(event.Perception) == 0 {
		t.Fatal("Volcengine returned no speech perception for the synthetic fixture")
	}
	perception, err := json.Marshal(event.Perception)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ASR_LIVE format=%s elapsed_ms=%d transcript=%q perception=%s", format, time.Since(start).Milliseconds(), event.Text, perception)
}

func replayLiveCapture(conn *websocket.Conn, fixture, format string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Re-encode a synthetic fixture at browser-like 24 kbps. Native Ogg and
	// live WebM are emitted incrementally at the input's audio clock.
	args := []string{
		"-hide_banner", "-loglevel", "error", "-re", "-i", fixture,
		"-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "24k",
	}
	if format == "ogg" {
		args = append(args, "-page_duration", "20000")
	} else {
		args = append(args, "-live", "1", "-cluster_time_limit", "100")
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", append(args, "-flush_packets", "1", "-f", format, "pipe:1")...)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	err = forwardCapture(conn, output)
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); err == nil {
		err = waitErr
	}
	if err != nil {
		return err
	}
	return conn.WriteMessage(websocket.TextMessage, []byte("end"))
}

func forwardCapture(conn *websocket.Conn, input io.Reader) error {
	buf := make([]byte, 4096)
	for {
		n, err := input.Read(buf)
		if n > 0 {
			if sendErr := conn.WriteMessage(websocket.BinaryMessage, buf[:n]); sendErr != nil {
				return sendErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
