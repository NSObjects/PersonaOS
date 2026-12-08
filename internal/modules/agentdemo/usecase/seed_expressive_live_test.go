package usecase

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/components/model"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speech"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/voiceconfig"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	seedLiveProvider = "volcengine"
	seedLiveUser     = "user"
)

type seedLiveClient struct {
	tts.Client
	duplex  tts.DuplexSynthesizer
	caps    tts.CapabilityProvider
	stream  *seedLiveStream
	request tts.DuplexRequest
}

func (c *seedLiveClient) Capabilities() tts.Capabilities {
	return c.caps.Capabilities()
}

func (c *seedLiveClient) OpenDuplex(ctx context.Context, req tts.DuplexRequest) (tts.DuplexStream, error) {
	stream, err := c.duplex.OpenDuplex(ctx, req)
	if err != nil {
		return nil, err
	}
	c.request = req
	c.stream = &seedLiveStream{DuplexStream: stream}
	return c.stream, nil
}

type seedLiveStream struct {
	tts.DuplexStream
	submitted strings.Builder
}

func (s *seedLiveStream) SendText(ctx context.Context, text string) error {
	if err := s.DuplexStream.SendText(ctx, text); err != nil {
		return err
	}
	s.submitted.WriteString(text)
	return nil
}

func (s *seedLiveStream) Flush(ctx context.Context) error {
	return flushWaitingText(ctx, s.DuplexStream)
}

type seedLiveAudio struct {
	start  time.Time
	first  time.Duration
	data   []byte
	chunks int
}

func (a *seedLiveAudio) emit(chunk audio.Chunk) error {
	if len(chunk.Data) == 0 {
		return nil
	}
	if a.chunks == 0 {
		a.first = time.Since(a.start)
	}
	a.chunks++
	a.data = append(a.data, chunk.Data...)
	return nil
}

func (a *seedLiveAudio) save(t *testing.T, dir, name, user, reply, submitted string) {
	t.Helper()
	if len(a.data) < 100 || string(a.data[:4]) != "OggS" {
		t.Fatalf("expected Ogg Opus, got %d bytes", len(a.data))
	}
	file := name + ".ogg"
	if err := os.WriteFile(filepath.Join(dir, file), a.data, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"name": name, seedLiveUser: user, "reply": reply, "submitted": submitted,
		"first_audio_ms": a.first.Milliseconds(), "total_ms": time.Since(a.start).Milliseconds(),
		"bytes": len(a.data), "chunks": a.chunks, "file": file, "format": "ogg/opus 48000 mono",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("SEED_SAMPLE %s", raw)
}

// TestSeedExpressiveDemoLive uses actual cloud services with synthetic dialog.
// It validates transport, not subjective acting quality. Paired audio is
// retained for human listening. Ordinary unit tests never make paid calls.
func TestSeedExpressiveDemoLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_SEED_DEMO") != "1" {
		t.Skip("paid Seed expressive demo")
	}
	voiceID := os.Getenv("VOLCENGINE_TTS_VOICE")
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	dir := os.Getenv("PERSONAOS_SEED_ARTIFACT_DIR")
	if voiceID == "" || key == "" || os.Getenv("VOLCENGINE_API_KEY") == "" || dir == "" {
		t.Fatal("missing Seed voice, cloud credentials or artifact directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	client := newSeedLiveClient(t, seedLiveProvider)
	t.Run("paired", func(t *testing.T) {
		runSeedPairs(t, client, voiceID, dir)
	})
	t.Run("agent", func(t *testing.T) {
		runSeedAgent(t, client, key, voiceID, dir)
	})
}

func newSeedLiveClient(t *testing.T, provider string) *seedLiveClient {
	t.Helper()
	client, err := voiceconfig.NewTTS(os.Getenv, provider)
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
		t.Fatal("Seed duplex unsupported")
	}
	caps, ok := client.(tts.CapabilityProvider)
	if !ok {
		t.Fatal("Seed capability information missing")
	}
	recorder := &seedLiveClient{Client: client, duplex: duplex, caps: caps}
	if !expressiveVoiceEnabled(provider, recorder) {
		t.Fatal("Seed inline tag capability unavailable")
	}
	t.Logf("SEED_MODEL %q", caps.Capabilities().Model)
	return recorder
}

func runSeedPairs(t *testing.T, client *seedLiveClient, voiceID, dir string) {
	t.Helper()
	for _, pair := range []struct {
		name   string
		events []control.Event
	}{
		{"celebration", []control.Event{
			{Kind: control.Voice, Value: expressiveSurprisedCode},
			{Kind: control.Text, Value: "什么？你真的过关了？"},
			{Kind: control.Sound, Value: expressiveLaughsCode},
			{Kind: control.Voice, Value: expressiveExcitedCode},
			{Kind: control.Text, Value: "太厉害了！这下终于能好好庆祝了！"},
		}},
		{"story", []control.Event{
			{Kind: control.Voice, Value: "whispering"},
			{Kind: control.Text, Value: "嘘，你听，门外好像有动静。"},
			{Kind: control.Sound, Value: "gasps"},
			{Kind: control.Voice, Value: expressiveSurprisedCode},
			{Kind: control.Text, Value: "原来是你呀！"},
			{Kind: control.Sound, Value: "chuckles"},
			{Kind: control.Text, Value: "可把我吓了一跳。"},
		}},
	} {
		t.Run(pair.name, func(t *testing.T) {
			plain, acted := encodeSeedFixture(t, pair.events)
			for _, mode := range []struct {
				suffix string
				text   string
				format tts.TextFormat
			}{
				{"plain", plain, tts.TextPlain},
				{"acted", acted, tts.TextInlineTag},
			} {
				t.Run(mode.suffix, func(t *testing.T) {
					a := synthesizeSeedSample(t, client, voiceID, mode.text, mode.format)
					a.save(t, dir, pair.name+"_"+mode.suffix, "", plain, mode.text)
				})
			}
		})
	}
}

func encodeSeedFixture(t *testing.T, events []control.Event) (string, string) {
	t.Helper()
	var encoder speech.Encoder
	var plain, acted strings.Builder
	for _, event := range events {
		if event.Kind == control.Text {
			plain.WriteString(event.Value)
		}
		text, issue := encoder.Write(event)
		if issue != "" {
			t.Fatalf("invalid fixed listening fixture: %s", issue)
		}
		acted.WriteString(text)
	}
	text, issue := encoder.FinishMessage()
	if issue != "" {
		t.Fatalf("invalid fixed listening fixture: %s", issue)
	}
	acted.WriteString(text)
	return plain.String(), acted.String()
}

func synthesizeSeedSample(t *testing.T, client *seedLiveClient, voiceID, text string, textFormat tts.TextFormat) seedLiveAudio {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), voiceTimeout)
	defer cancel()
	format := ttsOutputFormat(seedLiveProvider, true)
	a := seedLiveAudio{start: time.Now()}
	stream, err := client.OpenDuplex(ctx, tts.DuplexRequest{Voice: voiceID, Format: format, TextFormat: textFormat})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan error, 1)
	go func() {
		done <- receiveReplyAudio(ctx, stream, format, maxVoiceAudioBytes, a.emit)
	}()
	// Complete fixtures isolate the effect of labels; the agent subtest
	// below exercises actual incremental model text.
	err = stream.SendText(ctx, text)
	if err == nil {
		err = stream.CloseSend(ctx)
	}
	if err != nil {
		cancel()
	}
	receiveErr := <-done
	if err := replyStreamError(err, receiveErr); err != nil {
		t.Fatal(err)
	}
	return a
}

func runSeedAgent(t *testing.T, client *seedLiveClient, key, voiceID, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	chatModel := newSeedDemoChatModel(t, ctx, key)
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: "探险伙伴", Persona: "豪爽自信，爱冒险，幽默但尊重朋友的决定。"},
		Voice:     &domain.Resource{Provider: seedLiveProvider, Reference: voiceID, Enabled: true},
	}}
	chat := NewChatUsecase(config, chatModel)
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return client, nil
	}, audio.Format{})
	history := make([]Message, 0, 8)
	for _, turn := range []struct {
		name string
		user string
	}{
		{"agent_01", "这关我卡了三天了，太烦了。"},
		{"agent_02", "不玩了，我想先休息。"},
		{"agent_03", "刚才歇了一会儿，回来居然过关了！"},
		{"agent_04", "今天到这里，明天再玩吧。"},
	} {
		a := seedLiveAudio{start: time.Now()}
		out, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: turn.user, History: history}, a.emit)
		if err != nil {
			t.Fatalf("%s: %v", turn.name, err)
		}
		if client.request.TextFormat != tts.TextInlineTag || strings.TrimSpace(out.Reply) == "" || client.stream == nil {
			t.Fatalf("%s: expressive reply unavailable", turn.name)
		}
		submitted := client.stream.submitted.String()
		// These fixtures contain no literal framed codes; those are covered
		// by the deterministic decoder tests.
		if strings.Contains(out.Reply, "@{") || strings.Contains(submitted, "@{") {
			t.Fatalf("%s: framed control leaked", turn.name)
		}
		a.save(t, dir, turn.name, turn.user, out.Reply, submitted)
		history = append(history, Message{Role: seedLiveUser, Content: turn.user}, Message{Role: "assistant", Content: out.Reply})
	}
}

func newSeedDemoChatModel(t *testing.T, ctx context.Context, key string) model.AgenticModel {
	t.Helper()
	timeout, retries, store := 40*time.Second, 0, false
	chatModel, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey: key, Model: "deepseek-flash", BaseURL: "https://api.deepseek.com",
		Timeout: &timeout, MaxRetries: &retries, Store: &store,
		ExtraFields: map[string]any{"reasoning": map[string]any{"effort": "none"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return chatModel
}
