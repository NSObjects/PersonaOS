package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const (
	memoryCancelAfterReply = "cancel_after_reply"
	memoryDeliveryError    = "delivery_error"
)

func TestManagedTurnMemoryWaitsForDelivery(t *testing.T) {
	for _, voiceTurn := range []bool{false, true} {
		name := "text"
		if voiceTurn {
			name = "voice"
		}
		t.Run(name, func(t *testing.T) {
			for _, outcome := range []string{"success", memoryDeliveryError, memoryCancelAfterReply} {
				t.Run(outcome, func(t *testing.T) {
					testManagedMemoryDelivery(t, voiceTurn, outcome)
				})
			}
		})
	}
}

func testManagedMemoryDelivery(t *testing.T, voiceTurn bool, outcome string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(conversationTestContext(), 5*time.Second)
	defer cancel()
	cfg := continuityConfig()
	scope := memory.Scope{OwnerID: 7, CharacterID: cfg.value.Character.ID}
	store, _ := coreCacheFixture()
	pending := &coreRuntimeStoreStub{coreCacheStoreStub: store, queued: make(chan memory.Exchange, 2)}
	service := NewMemoryService(NewCachedMemoryStore(pending))
	chat := NewChatUsecase(cfg, &continuityChatModel{}).WithMemory(service)
	registry := NewConversationSessions()
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion, Remember: true}
	var tail <-chan struct{}
	var delivered bool
	deliveryErr := errors.New("terminal delivery failed")
	afterReply := func(out ChatOutput, err error) (ChatOutput, error) {
		if err != nil {
			return out, err
		}
		if !out.MemoryQueued {
			t.Error("memory slot was not reserved before delivery")
		}
		service.mu.Lock()
		tail = service.tails[scope]
		service.mu.Unlock()
		if tail == nil {
			t.Error("reserved writer missing")
		}
		if outcome == memoryCancelAfterReply {
			cancel()
		}
		return out, nil
	}
	deliver := func() error {
		delivered = true
		select {
		case exchange := <-pending.queued:
			t.Errorf("memory persisted before terminal delivery: %+v", exchange)
		case <-time.After(20 * time.Millisecond):
		}
		if outcome == memoryDeliveryError {
			return deliveryErr
		}
		return nil
	}
	out, err := runManagedMemoryDelivery(ctx, voiceTurn, cfg, chat, registry, in, afterReply, deliver, t)
	var wantErr error
	switch outcome {
	case memoryDeliveryError:
		wantErr = deliveryErr
	case memoryCancelAfterReply:
		wantErr = context.Canceled
	}
	if !errors.Is(err, wantErr) || out.MemoryQueued != (wantErr == nil) || delivered != (outcome != memoryCancelAfterReply) {
		t.Fatalf("out=%+v err=%v delivered=%t, want err=%v", out, err, delivered, wantErr)
	}
	assertManagedMemoryCleanup(t, service, pending.queued, tail, scope, in, out, wantErr)
}

func runManagedMemoryDelivery(ctx context.Context, voiceTurn bool, cfg *fakeConfigReader, chat *ChatUsecase, registry *ConversationSessions, in ChatInput, afterReply func(ChatOutput, error) (ChatOutput, error), deliver func() error, t *testing.T) (ChatOutput, error) {
	t.Helper()
	if voiceTurn {
		voice := NewVoiceUsecase(cfg, nil, func(string) (tts.Client, error) {
			return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, nil
		}, audio.Format{})
		turn, beginErr := registry.BeginVoice(ctx, in)
		if beginErr != nil {
			return ChatOutput{}, beginErr
		}
		return turn.RunSpeech(ctx, SpeechTurn{
			Recognize: func(context.Context) (SpeechRecognition, error) {
				return SpeechRecognition{Text: in.Message}, nil
			},
			Reply: func(runCtx context.Context, input ChatInput) (ChatOutput, error) {
				return afterReply(voice.StreamReply(runCtx, chat, input, func(audio.Chunk) error { return nil }))
			},
			Deliver: func(result ChatOutput) error {
				if !result.MemoryQueued {
					t.Error("terminal response lost memory admission")
				}
				return deliver()
			},
		})
	}
	turn, beginErr := registry.Begin(ctx, in)
	if beginErr != nil {
		return ChatOutput{}, beginErr
	}
	return turn.RunWithDelivery(ctx, func(runCtx context.Context, input ChatInput) (ChatOutput, error) {
		return afterReply(chat.Chat(runCtx, input))
	}, deliver)
}

func assertManagedMemoryCleanup(t *testing.T, service *MemoryService, queued <-chan memory.Exchange, tail <-chan struct{}, scope memory.Scope, in ChatInput, out ChatOutput, wantErr error) {
	t.Helper()
	// Wait for the reserved writer to release its FIFO slot, even on abort.
	select {
	case <-tail:
	case <-time.After(3 * time.Second):
		t.Fatal("memory writer did not release reservation")
	}
	if wantErr == nil {
		assertQueuedCoreExchange(t, queued, scope, in, out.Reply)
	}
	select {
	case exchange := <-queued:
		t.Fatalf("failed or duplicate exchange persisted: %+v", exchange)
	default:
	}
	if service.extracting(scope) {
		t.Fatal("memory reservation leaked")
	}
	service.mu.Lock()
	lease := service.turns[scope]
	service.mu.Unlock()
	if lease != nil {
		t.Fatal("memory turn lease leaked")
	}
}
