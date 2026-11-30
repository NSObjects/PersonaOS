package acting_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	speech "github.com/NSObjects/go-speech"
	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
)

type sample struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Tagged bool `json:"tagged"`
}

func TestActingAudioLive(t *testing.T) {
	dir := os.Getenv("ACTING_AUDIO_DIR")
	if dir == "" {
		t.Skip("explicit paid audio experiment")
	}
	key, voice := os.Getenv("VOLCENGINE_API_KEY"), os.Getenv("VOLCENGINE_TTS_VOICE")
	if key == "" || voice == "" {
		t.Fatal("VOLCENGINE_API_KEY and VOLCENGINE_TTS_VOICE are required")
	}
	model := os.Getenv("VOLCENGINE_TTS_MODEL_ID")
	if model == "" {
		t.Fatal("set VOLCENGINE_TTS_MODEL_ID to the Seed-TTS 3.0 resource ID for the selected voice")
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil { t.Fatal(err) }
	var samples []sample
	if err = json.Unmarshal(data, &samples); err != nil { t.Fatal(err) }
	if len(samples) == 0 { t.Fatal("empty audio manifest") }
	client, err := speech.NewTTS(speech.VolcengineTTS{APIKey:key, ModelID:model})
	if err != nil { t.Fatal(err) }
	if closer, ok := client.(io.Closer); ok { defer closer.Close() }
	duplex, ok := client.(tts.DuplexSynthesizer)
	if !ok { t.Fatal("duplex unsupported") }
	format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate:16000, Channels:1}
	namePattern := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	for _, s := range samples {
		t.Run(s.Name, func(t *testing.T) {
			if !namePattern.MatchString(s.Name) || s.Text == "" { t.Fatal("invalid sample") }
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			textFormat := tts.TextPlain
			if s.Tagged { textFormat = tts.TextInlineTag }
			start := time.Now()
			stream, err := duplex.OpenDuplex(ctx, tts.DuplexRequest{Voice:voice, Format:format, TextFormat:textFormat})
			if err != nil { t.Fatal(err) }
			defer stream.Close()
			sent := make(chan error, 1)
			go func() {
				if err := stream.SendText(ctx, s.Text); err != nil { sent <- err; cancel(); return }
				err := stream.CloseSend(ctx)
				sent <- err
				if err != nil { cancel() }
			}()
			var pcm []byte
			var first time.Duration
			for {
				chunk, err := stream.Recv(ctx)
				if errors.Is(err, io.EOF) { break }
				if err != nil { t.Fatal(err) }
				if chunk.Format != format { t.Fatalf("unexpected format: %+v",chunk.Format) }
				if len(pcm)==0 && len(chunk.Data)>0 { first = time.Since(start) }
				pcm=append(pcm,chunk.Data...)
			}
			if err := <-sent; err != nil { t.Fatal(err) }
			if len(pcm)<3200 || len(pcm)%2!=0 { t.Fatalf("invalid PCM length %d",len(pcm)) }
			var wav bytes.Buffer
			wav.WriteString("RIFF")
			for _, v := range []any{uint32(36+len(pcm)), [8]byte{'W','A','V','E','f','m','t',' '}, uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16), [4]byte{'d','a','t','a'}, uint32(len(pcm))} {
				if err := binary.Write(&wav,binary.LittleEndian,v); err != nil { t.Fatal(err) }
			}
			wav.Write(pcm)
			if err := os.WriteFile(filepath.Join(dir,s.Name+".wav"),wav.Bytes(),0600); err != nil { t.Fatal(err) }
			t.Logf("AUDIO name=%s first_ms=%d total_ms=%d duration_ms=%d",s.Name,first.Milliseconds(),time.Since(start).Milliseconds(),len(pcm)/32)
		})
	}
}
