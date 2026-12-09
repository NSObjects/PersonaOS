package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

const (
	recallFixtureContent = "用户完成了木制书架"
	recallFixtureQuery   = `{"query":"书架 木工"}`
)

type recallStoreStub struct {
	*coreCacheStoreStub
	scope    memory.Scope
	hits     []memory.Entry
	calls    int
	err      error
	onSearch func()
}

func (s *recallStoreStub) SearchEntries(_ context.Context, scope memory.Scope, _ []string, limit int) ([]memory.Entry, error) {
	s.scope = scope
	s.calls++
	if s.onSearch != nil {
		s.onSearch()
	}
	if limit != memory.MaxRecallEntries {
		return nil, errors.New("invalid recall limit")
	}
	return s.hits, s.err
}

func recallToolFixture() (*MemoryService, *recallStoreStub, memory.Scope, []domain.Resource) {
	base, _ := coreCacheFixture()
	scope := memory.Scope{OwnerID: 71, CharacterID: 15}
	store := &recallStoreStub{
		coreCacheStoreStub: base,
		hits:              []memory.Entry{
			{ID: 11, Scope: scope, Kind: memory.EntryExperience, Content: recallFixtureContent, Evidence: memory.EntryEvidence{MessageID: 44, Quote: "private raw quote"}},
			{Scope: memory.Scope{OwnerID: 72, CharacterID: 15}, Content: "foreign scope"},
		},
	}
	resources := []domain.Resource{{Kind: domain.ResourceTool, Provider: builtinToolProvider, Reference: recallMemoryToolName, Enabled: true}}
	return NewMemoryService(NewCachedMemoryStore(store)), store, scope, resources
}

func TestRecallToolRequiresOptInAndPublishedBinding(t *testing.T) {
	service, _, scope, resources := recallToolFixture()
	lease := service.beginTurn(scope)
	defer service.endTurn(scope, lease)
	in := ChatInput{Remember: true, memoryLease: lease}
	if service.newRecallTool(in, scope, nil) != nil {
		t.Fatal("unbound recall exposed")
	}
	in.Remember = false
	if service.newRecallTool(in, scope, resources) != nil {
		t.Fatal("opt-out recall exposed")
	}
	in.Remember = true
	resources[0].Enabled = false
	if service.newRecallTool(in, scope, resources) != nil {
		t.Fatal("disabled recall exposed")
	}
	resources[0].Enabled = true
	if service.newRecallTool(in, scope, resources) == nil {
		t.Fatal("authorized recall missing")
	}
}

func TestRecallReturnsOnlyScopedSummaryOnce(t *testing.T) {
	service, store, scope, resources := recallToolFixture()
	lease := service.beginTurn(scope)
	defer service.endTurn(scope, lease)
	entry, ok := service.newRecallTool(ChatInput{Remember: true, memoryLease: lease}, scope, resources).(*memoryRecallTool)
	if !ok {
		t.Fatal("missing recall tool")
	}
	got, err := entry.InvokableRun(t.Context(), recallFixtureQuery)
	if err != nil || !strings.Contains(got, recallFixtureContent) || store.scope != scope || store.calls != 1 {
		t.Fatalf("recall=%s scope=%+v calls=%d err=%v", got, store.scope, store.calls, err)
	}
	for _, forbidden := range []string{"private raw quote", "foreign scope", "message_id", "owner_id"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("recall leaked %q", forbidden)
		}
	}
	got, err = entry.InvokableRun(t.Context(), recallFixtureQuery)
	if err != nil || got != recallMemoryUsed || store.calls != 1 {
		t.Fatalf("duplicate recall=%s err=%v", got, err)
	}
}

func TestRecallRejectsClearDuringSearch(t *testing.T) {
	service, store, scope, resources := recallToolFixture()
	lease := service.beginTurn(scope)
	defer service.endTurn(scope, lease)
	entry, ok := service.newRecallTool(ChatInput{Remember: true, memoryLease: lease}, scope, resources).(*memoryRecallTool)
	if !ok {
		t.Fatal("missing recall tool")
	}
	store.onSearch = func() {
		if err := service.mutateMemory(t.Context(), scope, func(ctx context.Context) error {
			return service.core.ClearMemory(ctx, scope)
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := entry.InvokableRun(t.Context(), recallFixtureQuery)
	if err != nil || got != recallMemoryUnavailable {
		t.Fatalf("cleared recall returned %s err=%v", got, err)
	}
}

func TestRecallRejectsUnexpectedScopeArguments(t *testing.T) {
	for _, raw := range []string{`{"query":"书架","owner_id":"72"}`, `{"query":""}`, `{"query":"a b c d e"}`, "null", `{"query":1}`} {
		if _, ok := recallKeywords(raw); ok {
			t.Fatalf("invalid recall accepted: %s", raw)
		}
	}
}

type recallCallingModel struct {
	fakeChatModel
	calls int
	ask   bool
}

func (m *recallCallingModel) Generate(_ context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	m.calls++
	if firstToolResult(messages[len(messages)-1]) != nil {
		return testAssistantMessage(testMessageText(messages[len(messages)-1]), nil), nil
	}
	if m.ask {
		for _, info := range model.GetCommonOptions(nil, opts...).Tools {
			if info.Name == recallMemoryToolName {
				return testAssistantMessage("", []schema.FunctionToolCall{{CallID: "recall-call", Name: info.Name, Arguments: recallFixtureQuery}}), nil
			}
		}
	}
	return testAssistantMessage("今天聊点有趣的事吧。", nil), nil
}

func TestAgentMemoryRecallIsOnDemand(t *testing.T) {
	service, store, scope, resources := recallToolFixture()
	// This test focuses on the actual Agent tool loop, not the archive writer.
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: scope.CharacterID, Name: "Keeper"},
		Tools:     resources,
	}}
	ctx := requestctx.WithUserID(t.Context(), scope.OwnerID)
	for _, ask := range []bool{false, true} {
		dialog := &recallCallingModel{ask: ask}
		u := NewChatUsecase(cfg, dialog).WithMemory(service)
		in := ChatInput{DeviceTypeID: 1, Message: "上次说的书架", Remember: true}
		release := u.beginMemoryTurn(ctx, &in, scope.CharacterID)
		reply, _, err := u.runChat(ctx, in, cfg.value, nil)
		release()
		want := 1
		if ask {
			want = 2
		}
		if err != nil || dialog.calls != want || strings.Contains(reply, recallFixtureContent) != ask {
			t.Fatalf("ask=%t reply=%q calls=%d err=%v", ask, reply, dialog.calls, err)
		}
		if store.calls != want-1 {
			t.Fatalf("ask=%t database recalls=%d", ask, store.calls)
		}
	}
}
