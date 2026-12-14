package usecase

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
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
		// Zero time means the caller set no fixed deadline: device replies are
		// bounded by transport idle progress, not a total turn budget.
		deadline, _ := ctx.Deadline()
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
	_, err := voice.DeviceReplyRuntime(chat)(t.Context(), ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := <-deadlines
	if !deadline.IsZero() {
		t.Fatalf("device reply deadline = %v, want none: the transport idle timeout owns the turn duration", deadline)
	}
}

func TestReceiveReplyAudioAppliesStreamBudget(t *testing.T) {
	const chunkBytes = deviceReplyRate * 2
	for _, tt := range []struct {
		name    string
		seconds int
		limit   int
		wantErr bool
	}{
		// Device replies consume PCM incrementally with no byte budget.
		{"device stream without byte budget", 100, 0, false},
		{"stream budget exceeded", 2, 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chunks := make(chan string, tt.seconds)
			for range tt.seconds {
				chunks <- strings.Repeat("\x00", chunkBytes)
			}
			close(chunks)
			format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: deviceReplyRate, Channels: 1}
			stream := &duplexStreamStub{format: format, chunks: chunks}
			err := receiveReplyAudio(t.Context(), stream, format, tt.limit, func(audio.Chunk) error { return nil })
			if (err != nil) != tt.wantErr {
				t.Fatalf("receive %d seconds with limit %d: got %v, want error %t", tt.seconds, tt.limit, err, tt.wantErr)
			}
		})
	}
}

type duplexStreamStub struct {
	format       audio.Format
	chunks       chan string
	audioPerText []byte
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
		if s.audioPerText != nil {
			return audio.Chunk{Format: s.format, Data: s.audioPerText}, nil
		}
		return audio.Chunk{Format: s.format, Data: []byte(text)}, nil
	}
}

func (s *duplexStreamStub) Close() error { return nil }

type longReplyModel struct{ fakeChatModel }

const (
	longReplySentence = "一二三四五六七八九十。"
	longReplyEnding   = "最后一句也要完整播报。"
)

func (*longReplyModel) Stream(context.Context, []*schema.AgenticMessage, ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	part := strings.Repeat(longReplySentence, 100)
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{
		testAssistantMessage(part, nil),
		testAssistantMessage(part+longReplyEnding, nil),
	}), nil
}

func TestDeviceReplySubmitsEntireLongChineseAnswer(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	chat := NewChatUsecase(config, &longReplyModel{})
	stream := &duplexStreamStub{chunks: make(chan string)}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: stream}, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var submitted strings.Builder
	out, err := voice.DeviceReplyRuntime(chat)(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		submitted.Write(chunk.Data)
		return nil
	})
	want := strings.Repeat(longReplySentence, 200) + longReplyEnding
	if err != nil || out.Reply != want || submitted.String() != want {
		t.Fatalf("device reply bytes=%d, TTS input bytes=%d, error=%v, want both texts to match all %d bytes", len(out.Reply), submitted.Len(), err, len(want))
	}
}

func TestDeviceReplyStreamsAudioPastFormerSizeLimit(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	chat := NewChatUsecase(config, &longReplyModel{})
	// Two model fragments produce 182 seconds of 24 kHz mono PCM.
	const bytesPerSegment = 91 * deviceReplyRate * 2
	stream := &duplexStreamStub{chunks: make(chan string), audioPerText: make([]byte, bytesPerSegment)}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: stream}, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var progress atomic.Int32
	ctx = WithDeviceReplyProgress(ctx, func() error {
		progress.Add(1)
		return nil
	})
	var received int
	_, err := voice.DeviceReplyRuntime(chat)(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		received += len(chunk.Data)
		return nil
	})
	if err != nil || received != 2*bytesPerSegment {
		t.Fatalf("device received %d audio bytes with error %v, want %d and nil", received, err, 2*bytesPerSegment)
	}
	// Each model fragment, TTS text send and audio chunk counts as progress.
	if got := progress.Load(); got < 6 {
		t.Fatalf("progress signals = %d, want at least 6", got)
	}
}

func TestVoiceReplyOverlapsHandshakeAndEmitsAudioBeforeModelCompletes(t *testing.T) {
	testCharacterModes(t, testVoiceReplyOverlap)
}

func testVoiceReplyOverlap(t *testing.T, structured bool) {
	t.Helper()
	release := make(chan struct{})
	started := make(chan struct{})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: runtimeTestCharacter(domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona}, structured),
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
	var starts atomic.Int32
	ctx = WithSpeechStart(ctx, func() error {
		starts.Add(1)
		return nil
	})
	var chunks []string
	out, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		if starts.Load() != 1 {
			t.Error("audio arrived before exactly one speech start")
		}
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
	testCharacterModes(t, testVoiceReplyCancellation)
}

func testVoiceReplyCancellation(t *testing.T, structured bool) {
	t.Helper()
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: runtimeTestCharacter(domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona}, structured),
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

func TestCanceledReplySkipsProviderOpen(t *testing.T) {
	for _, device := range []bool{false, true} {
		t.Run(map[bool]string{false: "eager", true: "lazy"}[device], func(t *testing.T) {
			testCanceledReplySkipsProviderOpen(t, device)
		})
	}
}

func testCanceledReplySkipsProviderOpen(t *testing.T, device bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Cancel exactly at the open boundary, after the lazy sender needs
	// synthesis. The stub ignores cancellation when opening immediately,
	// so this test observes whether the provider was actually invoked.
	ctx = WithExecutionObserver(ctx, func(event ExecutionEvent) {
		if event.Name == "Open TTS" && event.Phase == executionStart {
			cancel()
		}
	})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:      &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	if device {
		ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
			return DeviceSkillPlan{
				Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
				Dispatch: func(string) error {
					return nil
				},
			}
		})
	}
	opened := make(chan time.Time, 1)
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}, deadline: opened}, nil
	}, audio.Format{})
	chat := NewChatUsecase(config, &deviceControlTestModel{raw: streamTestMessage})
	run := voice.ReplyRuntime(chat)
	if device {
		run = voice.DeviceReplyRuntime(chat)
	}
	_, err := run(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
		t.Error("canceled reply produced audio")
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(opened) != 0 {
		t.Fatalf("device=%t provider opens=%d err=%v", device, len(opened), err)
	}
}

type lateAudioStream struct {
	duplexStreamStub
	cancel context.CancelFunc
	eof    bool
	calls  int
}

func (s *lateAudioStream) Recv(context.Context) (audio.Chunk, error) {
	s.calls++
	// Simulate a provider returning a successful buffered result, or EOF,
	// concurrently with cancellation rather than returning ctx.Err().
	if s.calls == 2 {
		s.cancel()
		if s.eof {
			return audio.Chunk{}, io.EOF
		}
	}
	return audio.Chunk{Format: s.format, Data: []byte{0, 0}}, nil
}

func TestReceiveReplyAudioRejectsLateChunkAndEOFOnCancellation(t *testing.T) {
	for _, eof := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: deviceReplyRate, Channels: 1}
		stream := &lateAudioStream{duplexStreamStub: duplexStreamStub{format: format}, cancel: cancel, eof: eof}
		emitted := 0
		err := receiveReplyAudio(ctx, stream, format, 0, func(audio.Chunk) error {
			emitted++
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || emitted != 1 || stream.calls != 2 {
			t.Fatalf("eof=%t emitted=%d calls=%d err=%v", eof, emitted, stream.calls, err)
		}
	}
}

func TestCameraReplySynthesizesOnlyAssistantText(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Version: 1, Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice: &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	config.value.DeviceType.HasCamera = true
	config.value.Capabilities.Vision.Enabled = true
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, nil
	}, audio.Format{})
	m := &cameraModel{ask: true}
	chat := NewChatUsecase(config, m)
	chat.visionProvider = VisionCompatible
	ctx := WithDeviceView(t.Context(), func(context.Context, uint64, bool) (DeviceView, error) { return freshView(), nil })
	var spoken strings.Builder
	out, err := voice.DeviceReplyRuntime(chat)(ctx, ChatInput{DeviceTypeID: 7, Message: "镜头里是什么？"}, func(chunk audio.Chunk) error {
		spoken.Write(chunk.Data)
		return nil
	})
	if err != nil || !m.received || spoken.String() != out.Reply || out.Reply == "" {
		t.Fatalf("got image=%t spoken=%q reply=%q err=%v, want only the grounded answer", m.received, spoken.String(), out.Reply, err)
	}
}
