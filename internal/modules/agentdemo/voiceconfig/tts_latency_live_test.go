package voiceconfig

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
)

const (
	probePrefix      = "今天真开心"
	probePunctuation = "。"
	probeTail        = "我们一起聊聊天吧。"
	probeHold        = 1200 * time.Millisecond
)

// TestAliyunFirstAudioLive isolates input punctuation timing from the LLM.
// It reports measurements, not latency thresholds, and never runs paid calls
// as part of ordinary unit tests.
func TestAliyunFirstAudioLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_TTS_LATENCY") != "1" {
		t.Skip("set PERSONAOS_TEST_TTS_LATENCY=1 to enable paid probe")
	}
	voice := os.Getenv("DASHSCOPE_TTS_VOICE")
	if voice == "" || os.Getenv("DASHSCOPE_API_KEY") == "" {
		t.Fatal("missing configured Aliyun voice or credential")
	}
	client, err := NewTTS(os.Getenv, providerAliyun)
	if err != nil {
		t.Fatal(err)
	}
	if closer, ok := client.(io.Closer); ok {
		t.Cleanup(func() {
			if err := closer.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	duplex, ok := client.(tts.DuplexSynthesizer)
	if !ok {
		t.Fatal("Aliyun duplex synthesis unavailable")
	}
	// Alternate order to reduce warm-connection and time-of-run bias.
	for i := range 3 {
		for _, early := range []bool{i%2 == 0, i%2 != 0} {
			runFirstAudioProbe(t, duplex, voice, i+1, early)
		}
	}
}

type probeAudioResult struct {
	first time.Duration
	bytes int
	err   error
}

func runFirstAudioProbe(t *testing.T, duplex tts.DuplexSynthesizer, voice string, sample int, early bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	format := audio.Format{Encoding: audio.EncodingOpus, SampleRate: 24000, Channels: 1}
	stream, err := duplex.OpenDuplex(ctx, tts.DuplexRequest{Voice: voice, Format: format})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	start := time.Now()
	done := make(chan probeAudioResult, 1)
	go func() {
		done <- collectProbeAudio(ctx, stream, start)
	}()
	prefix, tail := probePrefix, probePunctuation+probeTail
	if early {
		prefix, tail = probePrefix+probePunctuation, probeTail
	}
	if err := stream.SendText(ctx, prefix); err != nil {
		t.Fatal(err)
	}
	firstSent := time.Since(start)
	timer := time.NewTimer(probeHold)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-timer.C:
	}
	if err := stream.SendText(ctx, tail); err != nil {
		t.Fatal(err)
	}
	tailSent := time.Since(start)
	if err := stream.CloseSend(ctx); err != nil {
		t.Fatal(err)
	}
	inputClosed := time.Since(start)
	result := <-done
	if result.err != nil || result.bytes == 0 {
		t.Fatalf("audio bytes=%d err=%v", result.bytes, result.err)
	}
	punctuationSent := tailSent
	if early {
		punctuationSent = firstSent
	}
	t.Logf("TTS_LATENCY sample=%d early_punctuation=%t first_send_ms=%d punctuation_ms=%d tail_ms=%d close_ms=%d first_bytes_ms=%d audio_before_tail=%t bytes=%d",
		sample, early, firstSent.Milliseconds(), punctuationSent.Milliseconds(), tailSent.Milliseconds(),
		inputClosed.Milliseconds(), result.first.Milliseconds(), result.first < tailSent, result.bytes)
}

func collectProbeAudio(ctx context.Context, stream tts.DuplexStream, start time.Time) probeAudioResult {
	var out probeAudioResult
	for {
		chunk, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			out.err = err
			return out
		}
		if len(chunk.Data) > 0 && out.bytes == 0 {
			out.first = time.Since(start)
		}
		out.bytes += len(chunk.Data)
	}
}
