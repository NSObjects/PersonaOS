package usecase

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

type coreRuntimeStoreStub struct {
	*coreCacheStoreStub
	queued chan memory.Exchange
}

func (s *coreRuntimeStoreStub) AppendPending(_ context.Context, turn memory.Exchange) error {
	s.queued <- turn
	return nil
}

type countedMemoryChatModel struct {
	fakeChatModel
	calls atomic.Int32
}

func (m *countedMemoryChatModel) Generate(ctx context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	m.calls.Add(1)
	return m.fakeChatModel.Generate(ctx, messages, opts...)
}

func TestAgentCoreMemoryReadsCacheAndQueuesWithoutExtraction(t *testing.T) {
	scope := memory.Scope{OwnerID: 41, CharacterID: 15}
	store, _ := coreCacheFixture()
	store.values[scope] = memory.CoreMemory{Stable: "喜欢陶艺", Dynamic: "正在准备展览"}
	pending := &coreRuntimeStoreStub{coreCacheStoreStub: store, queued: make(chan memory.Exchange, 2)}
	service := NewMemoryService(NewCachedMemoryStore(pending))
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: scope.CharacterID, Name: "陪伴角色", Persona: "自然"},
	}}
	dialog := &countedMemoryChatModel{}
	u := NewChatUsecase(cfg, dialog).WithMemory(service)
	ctx := requestctx.WithUserID(context.Background(), scope.OwnerID)
	in := ChatInput{
		DeviceTypeID: 1, Message: "今天很开心", Remember: true,
		SessionID: "6cd7b268-c143-4a8e-96e6-fb0872e3efcb",
	}
	for turn := range 2 {
		if turn == 0 {
			in.Perception = []SpeechPerception{{Emotion: perceptionHappy}}
		} else {
			in.Perception = nil
		}
		out, err := u.Chat(ctx, in)
		if err != nil || !out.MemoryQueued {
			t.Fatalf("chat did not enqueue: %+v err=%v", out, err)
		}
		instruction := testMessageText(dialog.last[0])
		if !strings.Contains(instruction, store.values[scope].Stable) ||
			!strings.Contains(instruction, store.values[scope].Dynamic) {
			t.Fatal("published memory missing from agent instruction")
		}
		if hasPerception := strings.Contains(instruction, `"emotion":"happy"`); hasPerception != (turn == 0) {
			t.Errorf("turn %d got perception in prompt=%t, want %t", turn, hasPerception, turn == 0)
		}
		assertQueuedCoreExchange(t, pending.queued, scope, in, out.Reply)
	}
	if store.reads != 1 || dialog.calls.Load() != 2 {
		t.Fatalf("unexpected calls: database=%d model=%d", store.reads, dialog.calls.Load())
	}
}

func assertQueuedCoreExchange(t *testing.T, queued <-chan memory.Exchange, scope memory.Scope, in ChatInput, reply string) {
	t.Helper()
	select {
	case turn := <-queued:
		if turn.Scope != scope || turn.SessionID != in.SessionID || turn.User != in.Message || turn.Assistant != reply {
			t.Fatalf("incorrect pending exchange: %+v", turn)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending exchange was not stored")
	}
}

func TestCoreMemoryOptOutAndLookupFailure(t *testing.T) {
	store, _ := coreCacheFixture()
	store.readErr = errors.New("core lookup unavailable")
	pending := &coreRuntimeStoreStub{coreCacheStoreStub: store, queued: make(chan memory.Exchange, 1)}
	service := NewMemoryService(NewCachedMemoryStore(pending))
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 15, Name: "角色"},
	}}
	u := NewChatUsecase(cfg, &fakeChatModel{}).WithMemory(service)
	in := ChatInput{DeviceTypeID: 1, Message: "早上好"}
	out, err := u.Chat(context.Background(), in)
	if err != nil || out.MemoryQueued || store.reads != 0 {
		t.Fatalf("opt-out touched memory: %+v err=%v", out, err)
	}
	in.Remember = true
	in.SessionID = "5085462f-2edc-420a-a4aa-6cee39d62295"
	scope := memory.Scope{OwnerID: 41, CharacterID: 15}
	out, err = u.Chat(requestctx.WithUserID(context.Background(), scope.OwnerID), in)
	if err != nil || !out.MemoryQueued || store.reads != 1 {
		t.Fatalf("core lookup failure blocked chat: %+v err=%v", out, err)
	}
	assertQueuedCoreExchange(t, pending.queued, scope, in, out.Reply)
}

type clearFenceChatModel struct {
	fakeChatModel
	started chan struct{}
	release chan struct{}
}

func (m *clearFenceChatModel) Generate(ctx context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	close(m.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.release:
		return m.fakeChatModel.Generate(ctx, messages, opts...)
	}
}

func TestActiveChatDoesNotRestoreClearedMemory(t *testing.T) {
	scope := memory.Scope{OwnerID: 41, CharacterID: 15}
	store, _ := coreCacheFixture()
	store.values[scope] = memory.CoreMemory{Stable: "old preference"}
	pending := &coreRuntimeStoreStub{coreCacheStoreStub: store, queued: make(chan memory.Exchange, 1)}
	service := NewMemoryService(NewCachedMemoryStore(pending))
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: scope.CharacterID, Name: "Keeper"},
	}}
	dialog := &clearFenceChatModel{started: make(chan struct{}), release: make(chan struct{})}
	u := NewChatUsecase(cfg, dialog).WithMemory(service)
	ctx, cancel := context.WithTimeout(requestctx.WithUserID(t.Context(), scope.OwnerID), 5*time.Second)
	defer cancel()
	in := ChatInput{
		DeviceTypeID: 1, Message: "我想继续讨论今天的安排", Remember: true,
		SessionID: "6cd7b268-c143-4a8e-96e6-fb0872e3efcb",
	}
	type chatResult struct {
		out ChatOutput
		err error
	}
	done := make(chan chatResult, 1)
	go func() {
		out, err := u.Chat(ctx, in)
		done <- chatResult{out: out, err: err}
	}()
	select {
	case <-dialog.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := u.DeleteMemoryFact(ctx, in.DeviceTypeID, "all"); err != nil {
		t.Fatal(err)
	}
	close(dialog.release)
	select {
	case got := <-done:
		if got.err != nil || got.out.MemoryQueued || got.out.Reply == "" {
			t.Fatalf("reply after clear: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case got := <-pending.queued:
		t.Fatalf("old turn reached archive queue: %+v", got)
	default:
	}
}
