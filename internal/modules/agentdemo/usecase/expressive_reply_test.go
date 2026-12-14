package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	expressiveTestProvider  = "volcengine"
	expressiveHappyCode     = "happy"
	expressiveLaughsCode    = "laughs"
	expressiveExcitedCode   = "excited"
	expressiveSurprisedCode = "surprised"
)

type expressiveStubClient struct {
	duplexClientStub
	request tts.DuplexRequest
	inline  bool
}

func (c *expressiveStubClient) Capabilities() tts.Capabilities {
	caps := tts.Capabilities{Duplex: true, Model: "doubao-seed-tts-3.0"}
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
		marker := control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveSurprisedCode})
		for _, part := range []string{marker[:3], marker[3:], "你赢了！"} {
			if writer.Send(testAssistantMessage(part, nil), nil) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.release:
			writer.Send(testAssistantMessage(control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveExcitedCode})+"太棒了！数组[0]"+control.FormatMarker(control.Event{Kind: control.Voice, Value: "invented"})+control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode}), nil), nil)
		}
	}()
	return reader, nil
}

func TestExpressiveReplyStreamsAndKeepsPlainHistory(t *testing.T) {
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
	var events []ExecutionEvent
	ctx = WithExecutionObserver(ctx, func(event ExecutionEvent) { events = append(events, event) })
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
	if client.request.TextFormat != tts.TextInlineTag || !strings.Contains(testMessageText(m.last[0]), control.FormatMarker(control.Event{Kind: control.Sound, Value: "yawns"})) {
		t.Fatal("expressive mode did not configure the prompt and TTS request")
	}
	assertExpressiveSpeechTrace(t, events, spoken.String())
}

func assertExpressiveSpeechTrace(t *testing.T, events []ExecutionEvent, submitted string) {
	t.Helper()
	const submittedStage = "TTS submitted text"
	var start, end, audioEnd bool
	var replyFirstOutputs int
	for _, event := range events {
		switch {
		case event.Name == submittedStage && event.Phase == executionStart:
			start = strings.Contains(event.Input, "Expressive: true") &&
				strings.Contains(event.Input, "Model: doubao-seed-tts-3.0") &&
				strings.Contains(event.Input, "Text format: "+string(tts.TextInlineTag))
		case event.Name == submittedStage && event.Phase == executionEnd:
			end = event.Output == submitted
		case event.Name == "Spoken reply text" && event.Phase == executionFirst:
			replyFirstOutputs++
		case event.Name == "TTS audio stream" && event.Phase == executionEnd:
			audioEnd = strings.Contains(event.Output, "Audio bytes:") && strings.Contains(event.Output, "Sample rate: 48000 Hz")
		}
	}
	if !start || !end || !audioEnd || replyFirstOutputs != 1 {
		t.Fatalf("missing speech trace details: %+v", events)
	}
}

func TestExpressiveCapabilityGate(t *testing.T) {
	client := &expressiveStubClient{inline: true}
	if !expressiveVoiceEnabled(expressiveTestProvider, client) || !expressiveVoiceEnabled(domain.Seed3CloneProvider, client) ||
		expressiveVoiceEnabled("aliyun", client) || expressiveVoiceEnabled(expressiveTestProvider, &duplexClientStub{}) {
		t.Fatal("unexpected provider gate")
	}
	client.inline = false
	if expressiveVoiceEnabled(expressiveTestProvider, client) {
		t.Fatal("enabled without inline capability")
	}
}

func TestControlledReplyPreservesLiteralTextAndRejectsUnavailableControls(t *testing.T) {
	var spoken, preview strings.Builder
	output := newExpressiveControlOutput(func(text string, _ bool) error {
		spoken.WriteString(text)
		return nil
	}, func(string) {})
	literal := control.FormatMarker(control.Event{Kind: control.Action, Value: "wave"})
	raw := "邮箱demo@example.com，字面[happy]，" + control.EscapeText(literal) +
		control.FormatMarker(control.Event{Kind: control.Action, Value: "forward"}) +
		control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode})
	message := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant,
		Message:     testAssistantMessage(raw, nil),
	}
	reply, err := output.read(t.Context(), message, func(text string) error {
		preview.WriteString(text)
		return nil
	}, false)
	want := "邮箱demo@example.com，字面[happy]，" + literal
	if err != nil || reply != want || preview.String() != want || spoken.String() != "邮箱demo@example.com，字面happy，"+literal {
		t.Fatalf("reply=%q preview=%q spoken=%q err=%v", reply, preview.String(), spoken.String(), err)
	}
}

func TestControlledReplyDoesNotJoinMarkersAcrossMessages(t *testing.T) {
	var spoken strings.Builder
	output := newExpressiveControlOutput(func(text string, _ bool) error {
		spoken.WriteString(text)
		return nil
	}, func(string) {})
	marker := control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode})
	for _, part := range []string{marker[:len(marker)-1], "}" + streamTestMessage} {
		message := &adk.TypedMessageVariant[*schema.AgenticMessage]{
			AgenticRole: schema.AgenticRoleTypeAssistant,
			Message:     testAssistantMessage(part, nil),
		}
		if _, err := output.read(t.Context(), message, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := spoken.String(); got != "}"+streamTestMessage {
		t.Fatalf("got=%q want literal second message", got)
	}
}

func TestControlledReplyBatchesSoundWithFollowingSpeech(t *testing.T) {
	var submitted []string
	output := newExpressiveControlOutput(func(text string, _ bool) error {
		submitted = append(submitted, text)
		return nil
	}, func(string) {})
	for _, event := range []control.Event{
		{Kind: control.Sound, Value: expressiveLaughsCode},
		{Kind: control.Voice, Value: expressiveHappyCode},
	} {
		if err := output.emit(event); err != nil {
			t.Fatal(err)
		}
	}
	if len(submitted) != 0 {
		t.Fatalf("native tags submitted before speech: %v", submitted)
	}
	if err := output.emit(control.Event{Kind: control.Text, Value: streamTestMessage}); err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 1 || submitted[0] != "[laughs][happy]"+streamTestMessage {
		t.Fatalf("submitted=%v", submitted)
	}
}
