package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const expressiveTestProvider = "volcengine"

type expressiveStubClient struct {
	duplexClientStub
	request tts.DuplexRequest
	inline  bool
}

func (c *expressiveStubClient) Capabilities() tts.Capabilities {
	caps := tts.Capabilities{Duplex: true}
	if c.inline {
		caps.DuplexTextFormats = []tts.TextFormat{tts.TextInlineTag}
	}
	return caps
}

func (c *expressiveStubClient) OpenDuplex(ctx context.Context, req tts.DuplexRequest) (tts.DuplexStream, error) {
	c.request = req
	return c.duplexClientStub.OpenDuplex(ctx, req)
}

type expressiveStubModel struct {
	fakeChatModel
	release <-chan struct{}
}

func (m *expressiveStubModel) Stream(ctx context.Context, messages []*schema.AgenticMessage, _ ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	m.last = messages
	reader, writer := schema.Pipe[*schema.AgenticMessage](1)
	go func() {
		defer writer.Close()
		for _, part := range []string{"@{1", "6}", "你赢了！"} {
			if writer.Send(testAssistantMessage(part, nil), nil) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.release:
			writer.Send(testAssistantMessage("@{05}太棒了！数组[0]@{99}@{08}", nil), nil)
		}
	}()
	return reader, nil
}

func TestExpressiveReplyStreamsAndKeepsPlainHistory(t *testing.T) {
	t.Setenv("PERSONAOS_EXPRESSIVE_VOICE", "1")
	release := make(chan struct{})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: expressiveTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	m := &expressiveStubModel{release: release}
	chat := NewChatUsecase(config, m)
	client := &expressiveStubClient{duplexClientStub: duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, inline: true}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return client, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var spoken strings.Builder
	out, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		if spoken.Len() == 0 {
			if string(chunk.Data) != "[surprised]你赢了！" {
				t.Errorf("unexpected first text: %q", chunk.Data)
			}
			close(release)
		}
		spoken.Write(chunk.Data)
		return nil
	})
	if err != nil || out.Reply != "你赢了！太棒了！数组[0]" || spoken.String() != "[surprised]你赢了！[excited]太棒了！数组0" {
		t.Fatalf("reply=%q spoken=%q error=%v", out.Reply, spoken.String(), err)
	}
	if client.request.TextFormat != tts.TextInlineTag || !strings.Contains(testMessageText(m.last[0]), "@{36}") {
		t.Fatal("expressive mode did not configure the prompt and TTS request")
	}
}

func TestExpressiveCapabilityGate(t *testing.T) {
	client := &expressiveStubClient{inline: true}
	t.Setenv("PERSONAOS_EXPRESSIVE_VOICE", "")
	if expressiveVoiceEnabled(expressiveTestProvider, client) {
		t.Fatal("expressive mode enabled without opt-in")
	}
	t.Setenv("PERSONAOS_EXPRESSIVE_VOICE", "1")
	if !expressiveVoiceEnabled(expressiveTestProvider, client) || !expressiveVoiceEnabled(domain.Seed3CloneProvider, client) ||
		expressiveVoiceEnabled("aliyun", client) || expressiveVoiceEnabled(expressiveTestProvider, &duplexClientStub{}) {
		t.Fatal("unexpected provider gate")
	}
	client.inline = false
	if expressiveVoiceEnabled(expressiveTestProvider, client) {
		t.Fatal("enabled without inline capability")
	}
}

func TestExpressiveEncoderLiteralAndInvalidControls(t *testing.T) {
	var e expressiveReplyEncoder
	got := e.write("邮箱demo@example.com，字面[hap") + e.write("py]，@@{08}。@{99}@{08}") + e.finish()
	if got != "邮箱demo@example.com，字面happy，@{08}。" || e.plain.String() != "邮箱demo@example.com，字面[happy]，@{08}。" || e.issues != 2 {
		t.Fatalf("spoken=%q plain=%q issues=%d", got, e.plain.String(), e.issues)
	}
}
