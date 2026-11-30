package voiceconfig

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/asr"
	volcasr "github.com/NSObjects/go-speech/asr/providers/volcengine"
	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
)

// TestVolcengineExpressiveVoiceLive exercises native inline tags and speech
// perception with a synthetic recording. It does not certify emotion accuracy.
func TestVolcengineExpressiveVoiceLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_VOLC_EXPRESSIVE") != "1" {
		t.Skip("paid expressive speech probe")
	}
	voice := os.Getenv("VOLCENGINE_TTS_VOICE")
	if voice == "" || os.Getenv("VOLCENGINE_API_KEY") == "" {
		t.Fatal("VOLCENGINE_API_KEY and VOLCENGINE_TTS_VOICE are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := NewTTS(os.Getenv, providerVolcengine)
	if err != nil {
		t.Fatal(err)
	}
	defer closeProbeClient(t, client)
	format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: 16000, Channels: 1}
	duplex, ok := client.(tts.DuplexSynthesizer)
	if !ok {
		t.Fatal("Seed-TTS duplex unsupported")
	}
	pcm := synthesizeExpressiveProbe(t, ctx, duplex, voice, format)
	recognizeExpressiveProbe(t, ctx, pcm, format)
}

func closeProbeClient(t *testing.T, client any) {
	t.Helper()
	if closer, ok := client.(io.Closer); ok {
		if err := closer.Close(); err != nil {
			t.Error(err)
		}
	}
}

func synthesizeExpressiveProbe(t *testing.T, ctx context.Context, duplex tts.DuplexSynthesizer, voice string, format audio.Format) []byte {
	t.Helper()
	start := time.Now()
	stream, err := duplex.OpenDuplex(ctx, tts.DuplexRequest{Voice: voice, Format: format, TextFormat: tts.TextInlineTag})
	if err != nil {
		t.Fatal(err)
	}
	defer closeProbeClient(t, stream)
	// Split a native tag across model-like text chunks.
	for _, text := range []string{"[ha", "ppy]今天真开心！", "[sad]不过有一点舍不得。"} {
		if err := stream.SendText(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.CloseSend(ctx); err != nil {
		t.Fatal(err)
	}
	var pcm []byte
	var first time.Duration
	for {
		chunk, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if chunk.Format != format {
			t.Fatalf("unexpected audio format: %+v", chunk.Format)
		}
		if len(chunk.Data) > 0 && len(pcm) == 0 {
			first = time.Since(start)
		}
		pcm = append(pcm, chunk.Data...)
	}
	if len(pcm) < 3200 || len(pcm)%2 != 0 {
		t.Fatalf("invalid synthesized PCM: %d bytes", len(pcm))
	}
	t.Logf("Seed-TTS inline tag transport: first_audio_ms=%d bytes=%d", first.Milliseconds(), len(pcm))
	return pcm
}

func recognizeExpressiveProbe(t *testing.T, ctx context.Context, pcm []byte, format audio.Format) {
	t.Helper()
	client, err := NewASR(func(key string) string {
		if key == "PERSONAOS_ASR_PROVIDER" {
			return providerVolcengine
		}
		return os.Getenv(key)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeProbeClient(t, client)
	recognizer, ok := client.(asr.Recognizer)
	if !ok {
		t.Fatal("Seed-ASR complete audio recognition unsupported")
	}
	on, off := true, false
	cfg := asr.Config{Format: format, Options: asr.Options{
		UtteranceDetails: true,
		Provider: volcasr.Options{
			EnableEmotionDetection: &on, ShowSpeechRate: &on, ShowVolume: &on,
			EnableNonStream: &off,
		},
	}}
	start := time.Now()
	result, err := recognizer.Recognize(ctx, audio.Buffer{Data: pcm, Format: format}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, "开心") || !strings.Contains(result.Text, "舍不得") {
		t.Fatalf("unexpected recognition: %q", result.Text)
	}
	emotions, rates, volumes := 0, 0, 0
	for _, u := range result.Utterances {
		if u.Emotion != "" {
			emotions++
		}
		if u.SpeechRate != nil {
			rates++
		}
		if u.VolumeDB != nil {
			volumes++
		}
	}
	t.Logf("Seed-ASR perception: elapsed_ms=%d segments=%d emotion=%d speech_rate=%d volume=%d",
		time.Since(start).Milliseconds(), len(result.Utterances), emotions, rates, volumes)
	if emotions == 0 || rates == 0 || volumes == 0 {
		t.Fatal("requested perception metadata missing")
	}
}
