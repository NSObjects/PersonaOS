package usecase

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	streamTestVoice      = "voice"
	streamTestProvider   = "aliyun"
	streamTestCharacter  = "Demo"
	streamTestPersona    = "Friendly"
	streamTestMessage    = "你好"
	streamTestFirstReply = "**你好！**"
	streamTestFullReply  = "**你好！**欢迎你。"
)

type incrementalModel struct {
	fakeChatModel
	release <-chan struct{}
	started chan struct{}
}

func (m *incrementalModel) Stream(ctx context.Context, messages []*schema.AgenticMessage, _ ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	m.last = messages
	if m.started != nil {
		close(m.started)
	}
	reader, writer := schema.Pipe[*schema.AgenticMessage](1)
	go func() {
		defer writer.Close()
		if writer.Send(testAssistantMessage(streamTestFirstReply, nil), nil) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-m.release:
			writer.Send(testAssistantMessage("欢迎你。", nil), nil)
		}
	}()
	return reader, nil
}

type duplexClientStub struct {
	fakeSynthesizer
	stream   *duplexStreamStub
	openWait <-chan struct{}
	deadline chan<- time.Time
}

func (c *duplexClientStub) OpenDuplex(ctx context.Context, req tts.DuplexRequest) (tts.DuplexStream, error) {
	if c.deadline != nil {
		deadline, ok := ctx.Deadline()
		if !ok {
			return nil, errors.New("missing duplex deadline")
		}
		c.deadline <- deadline
	}
	if c.openWait != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.openWait:
		}
	}
	c.stream.format = req.Format
	return c.stream, nil
}

func TestDeviceReplyLeavesTimeForPacedPlayback(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	deadlines := make(chan time.Time, 1)
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}, deadline: deadlines}, nil
	}, audio.Format{})
	release := make(chan struct{})
	close(release)
	chat := NewChatUsecase(config, &incrementalModel{release: release})
	start := time.Now()
	_, err := voice.DeviceReplyRuntime(chat)(t.Context(), ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := <-deadlines
	if budget := deadline.Sub(start); budget < deviceReplyTimeout || budget > time.Since(start)+deviceReplyTimeout {
		t.Fatalf("device playback time budget = %s, want about %s", budget, deviceReplyTimeout)
	}
}

func TestReceiveReplyAudioAllowsLongUncompressedDeviceSpeech(t *testing.T) {
	const chunkBytes = deviceReplyRate * 2
	for _, tt := range []struct {
		name    string
		seconds int
		wantErr bool
	}{
		{"recitation", 100, false},
		{"above device limit", int(deviceReplyTimeout/time.Second) + 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chunks := make(chan string, tt.seconds)
			for range tt.seconds {
				chunks <- strings.Repeat("\x00", chunkBytes)
			}
			close(chunks)
			format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: deviceReplyRate, Channels: 1}
			stream := &duplexStreamStub{format: format, chunks: chunks}
			err := receiveReplyAudio(t.Context(), stream, format, func(audio.Chunk) error { return nil })
			if (err != nil) != tt.wantErr {
				t.Fatalf("receive %d seconds: got %v, want error %t", tt.seconds, err, tt.wantErr)
			}
		})
	}
}

type duplexStreamStub struct {
	format audio.Format
	chunks chan string
}

func (s *duplexStreamStub) SendText(ctx context.Context, text string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case s.chunks <- text:
		return nil
	}
}

func (s *duplexStreamStub) CloseSend(context.Context) error {
	close(s.chunks)
	return nil
}

func (s *duplexStreamStub) Recv(ctx context.Context) (audio.Chunk, error) {
	select {
	case <-ctx.Done():
		return audio.Chunk{}, ctx.Err()
	case text, ok := <-s.chunks:
		if !ok {
			return audio.Chunk{}, io.EOF
		}
		return audio.Chunk{Format: s.format, Data: []byte(text)}, nil
	}
}

func (s *duplexStreamStub) Close() error { return nil }

func TestVoiceReplyOverlapsHandshakeAndEmitsAudioBeforeModelCompletes(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	chatModel := &incrementalModel{release: release, started: started}
	chat := NewChatUsecase(config, chatModel)
	stream := &duplexStreamStub{chunks: make(chan string)}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: stream, openWait: started}, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var chunks []string
	out, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		chunks = append(chunks, string(chunk.Data))
		if len(chunks) == 1 {
			// The model cannot finish until the first audio chunk is delivered.
			close(release)
		}
		return nil
	})
	if err != nil || out.Reply != streamTestFullReply || len(chunks) != 2 || chunks[0] != "你好！" || chunks[1] != "欢迎你。" {
		t.Fatalf("streaming reply=%+v chunks=%v err=%v", out, chunks, err)
	}
	if len(chatModel.last) == 0 || !strings.Contains(testMessageText(chatModel.last[0]), streamTestPersona) ||
		!strings.Contains(testMessageText(chatModel.last[0]), "只输出可朗读文本") {
		t.Fatal("voice mode did not retain persona and spoken instructions")
	}
}

func TestVoiceReplyCancelsWhenAudioConsumerFails(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	chat := NewChatUsecase(config, &incrementalModel{release: make(chan struct{})})
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	expected := errors.New("client disconnected")
	_, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
		return expected
	})
	if !errors.Is(err, expected) {
		t.Fatalf("error=%v, want %v", err, expected)
	}
}

func TestSpeechInputTimingRecordsFirstSubmissionAndPunctuation(t *testing.T) {
	var timing speechInputTiming
	timing.recordSend("你好", 100*time.Millisecond, false)
	timing.recordSend("！", 180*time.Millisecond, false)
	timing.recordSend("欢迎你。", 250*time.Millisecond, false)
	if timing.firstSent != 100*time.Millisecond || timing.firstPunctuation != 180*time.Millisecond ||
		timing.firstRunes != 2 || timing.runes != 7 || timing.sends != 3 || timing.firstWasWaiting {
		t.Fatalf("unexpected timing: %+v", timing)
	}
	var waiting speechInputTiming
	waiting.recordSend(feedbackTestWaiting, 300*time.Millisecond, true)
	waiting.recordSend(streamTestMessage, 600*time.Millisecond, false)
	if !waiting.firstWasWaiting || waiting.firstPunctuation != waiting.firstSent || waiting.sends != 2 {
		t.Fatalf("unexpected waiting timing: %+v", waiting)
	}
}
