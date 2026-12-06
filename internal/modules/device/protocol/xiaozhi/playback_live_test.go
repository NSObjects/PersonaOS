package xiaozhi_test

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/audio/codec/opus"
	"github.com/NSObjects/go-speech/tts"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/voiceconfig"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestSeedDevicePlaybackLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_DEVICE_PLAYBACK") != "1" {
		t.Skip("paid device playback format probe")
	}
	voice := os.Getenv("VOLCENGINE_TTS_VOICE")
	if voice == "" || os.Getenv("VOLCENGINE_API_KEY") == "" {
		t.Fatal("NOT VALIDATED: Seed voice or credentials missing")
	}
	client, err := voiceconfig.NewTTS(os.Getenv, "volcengine")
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
		t.Fatal("configured Seed client lacks duplex synthesis")
	}
	t.Run("continuous", func(t *testing.T) {
		probeDevicePlayback(t, duplex, voice, false)
	})
	t.Run("flush", func(t *testing.T) {
		probeDevicePlayback(t, duplex, voice, true)
	})
	if clone := os.Getenv("VOLCENGINE_TTS_CLONE_VOICE"); clone != "" && clone != voice {
		t.Run("clone", func(t *testing.T) {
			probeDevicePlayback(t, duplex, clone, false)
		})
	}
}

func probeDevicePlayback(t *testing.T, duplex tts.DuplexSynthesizer, voice string, flush bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	format := audio.Format{Encoding: audio.EncodingOpus, SampleRate: 48000, Channels: 1}
	stream, err := duplex.OpenDuplex(ctx, tts.DuplexRequest{Voice: voice, Format: format})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	sent := make(chan error, 1)
	go func() {
		defer close(sent)
		err := sendDeviceProbe(ctx, stream, flush)
		if err != nil {
			cancel()
		}
		sent <- err
	}()
	count, duration, receiveErr := receiveDeviceProbe(ctx, stream, format)
	if receiveErr != nil {
		cancel()
	}
	if err := <-sent; err != nil && receiveErr == nil {
		t.Fatal(err)
	}
	if receiveErr != nil {
		t.Fatalf("device playback compatibility NOT VALIDATED: %v (accepted packets=%d)", receiveErr, count)
	}
	t.Logf("DEVICE_PLAYBACK packets=%d encoded_duration_ms=%d frame_ms=%d decoder_hz=%d flush=%t",
		count, duration.Milliseconds(), xiaozhi.PlaybackFrameDuration, xiaozhi.PlaybackRate, flush)
}

func sendDeviceProbe(ctx context.Context, stream tts.DuplexStream, flush bool) error {
	if err := stream.SendText(ctx, "稍等一下。"); err != nil {
		return err
	}
	if flush {
		flusher, ok := stream.(interface{ Flush(context.Context) error })
		if !ok {
			return errors.New("configured Seed stream lacks Flush")
		}
		if err := flusher.Flush(ctx); err != nil {
			return err
		}
	}
	if err := stream.SendText(ctx, "我们一起去公园散步吧。"); err != nil {
		return err
	}
	return stream.CloseSend(ctx)
}

func receiveDeviceProbe(ctx context.Context, stream tts.DuplexStream, format audio.Format) (int, time.Duration, error) {
	var playback xiaozhi.Playback
	var duration time.Duration
	count := 0
	emit := func(packet []byte) error {
		d, err := opus.PacketDuration(packet)
		if err != nil {
			return err
		}
		duration += d
		count++
		return nil
	}
	for {
		chunk, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return count, duration, playback.Finish(emit)
		}
		if err != nil {
			return count, duration, err
		}
		if chunk.Format != format {
			return count, duration, errors.New("Seed output format changed")
		}
		if err := playback.Write(chunk.Data, func(packet []byte) error {
			d, err := opus.PacketDuration(packet)
			if err != nil {
				return err
			}
			duration += d
			count++
			return nil
		}); err != nil {
			return count, duration, err
		}
	}
}
