package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/transport"
	"github.com/NSObjects/go-speech/tts"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

type warmupClientStub struct {
	tts.Client
	pool transport.PoolCapabilities
	warm func(context.Context, string, int) error
}

func (c *warmupClientStub) Capabilities() tts.Capabilities {
	return tts.Capabilities{Pool: c.pool}
}

func (c *warmupClientStub) Warmup(ctx context.Context, voice string, count int) error {
	return c.warm(ctx, voice, count)
}

func TestWarmupTargetCapabilities(t *testing.T) {
	const testVoice = "test-voice"
	full := transport.PoolCapabilities{Supported: true, Enabled: true, Warmup: true, Duplex: true}
	for _, tc := range []struct {
		name   string
		change func(*transport.PoolCapabilities)
		voice  string
		want   string
		ok     bool
	}{
		{name: "shared", voice: testVoice, ok: true},
		{name: "voice-specific", change: func(p *transport.PoolCapabilities) { p.VoiceSpecific = true }, voice: testVoice, want: testVoice, ok: true},
		{name: "missing voice", change: func(p *transport.PoolCapabilities) { p.VoiceSpecific = true }},
		{name: "unsupported", change: func(p *transport.PoolCapabilities) { p.Supported = false }},
		{name: "disabled", change: func(p *transport.PoolCapabilities) { p.Enabled = false }},
		{name: "no warmup", change: func(p *transport.PoolCapabilities) { p.Warmup = false }},
		{name: "no duplex", change: func(p *transport.PoolCapabilities) { p.Duplex = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := full
			if tc.change != nil {
				tc.change(&pool)
			}
			_, voice, ok := warmupTarget(&warmupClientStub{pool: pool}, tc.voice)
			if ok != tc.ok || voice != tc.want {
				t.Fatalf("warmup target: %q, %v", voice, ok)
			}
		})
	}
	if _, _, ok := warmupTarget(nil, ""); ok {
		t.Fatal("nil client enabled warmup")
	}
}

func TestTTSWarmupCancellationReleasesSnapshot(t *testing.T) {
	started, released := make(chan struct{}), make(chan struct{})
	client := &warmupClientStub{
		pool: transport.PoolCapabilities{Supported: true, Enabled: true, Warmup: true, Duplex: true, VoiceSpecific: true},
		warm: func(ctx context.Context, voice string, count int) error {
			if voice != streamTestVoice || count != 1 {
				t.Errorf("unexpected warmup target %q/%d", voice, count)
			}
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Voice: &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	voice := NewVoiceUsecase(config, nil, nil, audio.Format{}).
		WithRuntimeResolver(func(context.Context) (VoiceRuntime, error) {
			t.Error("warmup triggered configuration refresh")
			return VoiceRuntime{}, errors.New("unexpected refresh")
		}).
		WithWarmupRuntimeResolver(func() (VoiceRuntime, bool) {
			return VoiceRuntime{
				Factory: func(string) (tts.Client, error) { return client, nil },
				Release: func() { close(released) },
			}, true
		})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	stop := voice.StartTTSWarmup(ctx, 7)
	defer stop()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("warmup did not start")
	}
	stop()
	stop()
	select {
	case <-released:
	default:
		t.Fatal("warmup did not release client snapshot")
	}
}

func TestTTSWarmupFailureDoesNotGateSpeech(t *testing.T) {
	started, fail := make(chan struct{}), make(chan struct{})
	client := &warmupClientStub{
		pool: transport.PoolCapabilities{Supported: true, Enabled: true, Warmup: true, Duplex: true},
		warm: func(ctx context.Context, _ string, _ int) error {
			close(started)
			select {
			case <-fail:
				return errors.New("warmup fixture failed")
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Voice: &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) { return client, nil }, audio.Format{})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	turn, err := NewDeviceConversation("warmup", 7).BeginVoice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out, err := turn.RunSpeech(ctx, SpeechTurn{
		Warmup: voice.StartTTSWarmup,
		Recognize: func(ctx context.Context) (SpeechRecognition, error) {
			select {
			case <-started:
				return SpeechRecognition{Text: streamTestMessage}, nil
			case <-ctx.Done():
				return SpeechRecognition{}, ctx.Err()
			}
		},
		Reply: func(context.Context, ChatInput) (ChatOutput, error) {
			close(fail)
			return ChatOutput{Reply: sessionTestReply}, nil
		},
	})
	if err != nil || out.Reply != sessionTestReply {
		t.Fatalf("warmup affected reply: %+v %v", out, err)
	}
}

func TestWarmupNeverFallsBackToDynamicRefresh(t *testing.T) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Voice: &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	voice := NewVoiceUsecase(config, nil, nil, audio.Format{}).
		WithRuntimeResolver(func(context.Context) (VoiceRuntime, error) {
			t.Error("warmup called the main runtime resolver")
			return VoiceRuntime{}, errors.New("unexpected refresh")
		})
	voice.warmTTS(t.Context(), 7)
	var attempts int
	voice.WithWarmupRuntimeResolver(func() (VoiceRuntime, bool) {
		attempts++
		return VoiceRuntime{}, false
	})
	voice.warmTTS(t.Context(), 7)
	if attempts != 1 {
		t.Fatalf("warmup tried to acquire %d leases", attempts)
	}
}
