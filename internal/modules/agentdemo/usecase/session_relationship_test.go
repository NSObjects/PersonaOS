package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

const (
	relationshipOldAgreement = "约好周末一起讨论木工"
	relationshipNewAgreement = "约好下次一起讨论绘画"
	relationshipQuestion     = "我们之前约好了什么"
)

func TestRelationshipContextRespectsCharacterAndMemoryOptIn(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	cfg := continuityConfig()
	scope := memory.Scope{OwnerID: requestctx.GetUserID(ctx), CharacterID: cfg.value.Character.ID}
	other := memory.Scope{OwnerID: scope.OwnerID, CharacterID: 102}
	store, _ := coreCacheFixture()
	store.values[scope] = memory.CoreMemory{Stable: relationshipOldAgreement}
	store.values[other] = memory.CoreMemory{Stable: relationshipNewAgreement}
	pending := &coreRuntimeStoreStub{coreCacheStoreStub: store, queued: make(chan memory.Exchange, 4)}
	dialog := &continuityChatModel{}
	chat := NewChatUsecase(cfg, dialog).WithMemory(NewMemoryService(NewCachedMemoryStore(pending)))
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion, Remember: true}
	runContinuityChat(t, registry, in, chat, nil)
	assertRelationshipPrompt(t, dialog, relationshipOldAgreement, relationshipNewAgreement)
	assertRelationshipArchive(t, pending.queued, scope, in)

	cfg.value.Character.ID = other.CharacterID
	in.Message = relationshipQuestion
	runContinuityChat(t, registry, in, chat, nil)
	assertRelationshipPrompt(t, dialog, relationshipNewAgreement, relationshipOldAgreement)
	assertContinuityMessages(t, dialog.last, in.Message)
	assertRelationshipArchive(t, pending.queued, other, in)

	// Same-role short-term continuity does not depend on long-term opt-in.
	in.Remember = false
	in.Message = "继续聊刚才的话题"
	runContinuityChat(t, registry, in, chat, nil)
	assertRelationshipPrompt(t, dialog, "", relationshipNewAgreement)
	assertContinuityMessages(t, dialog.last, in.Message, relationshipQuestion)
	if store.reads != 2 {
		t.Fatalf("opt-out read durable memory: reads=%d", store.reads)
	}

	// Another session does not inherit the current session's short-term history.
	in.SessionID = uuid.NewString()
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message)
}

func assertRelationshipArchive(t *testing.T, queued <-chan memory.Exchange, scope memory.Scope, in ChatInput) {
	t.Helper()
	select {
	case turn := <-queued:
		if turn.Scope != scope || turn.SessionID != in.SessionID || turn.User != in.Message || strings.TrimSpace(turn.Assistant) == "" {
			t.Fatalf("invalid relationship archive: %+v", turn)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("relationship archive was not queued")
	}
}

func assertRelationshipPrompt(t *testing.T, dialog *continuityChatModel, want, forbidden string) {
	t.Helper()
	var combined strings.Builder
	for _, msg := range dialog.last {
		combined.WriteString(testMessageText(msg))
	}
	text := combined.String()
	if want != "" && !strings.Contains(text, want) {
		t.Fatalf("missing scoped relationship context %q", want)
	}
	if strings.Contains(text, forbidden) {
		t.Fatalf("unexpected relationship context %q", forbidden)
	}
}

func TestCanceledCharacterTransitionKeepsCommittedHistory(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	cfg := continuityConfig()
	dialog := &continuityChatModel{}
	chat := NewChatUsecase(cfg, dialog)
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion}
	runContinuityChat(t, registry, in, chat, nil)
	cfg.value.Character.ID = 102
	in.Message = continuityFailedQuestion
	turn, err := registry.Begin(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err = turn.Run(canceled, func(runCtx context.Context, input ChatInput) (ChatOutput, error) {
		out, runErr := chat.Chat(runCtx, input)
		cancel()
		return out, runErr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled transition=%v", err)
	}
	cfg.value.Character.ID = 101
	in.Message = relationshipQuestion
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message, continuityFirstQuestion)
}
