package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

const (
	idleFixtureCharacter = 101
	idleFixtureReply     = "你后来完成那个书架了吗？"
)

func idleSessionFixture(t *testing.T) (*ConversationSessions, ChatInput, *conversationSession) {
	t.Helper()
	registry := NewConversationSessions()
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion}
	turn, err := registry.Begin(conversationTestContext(), in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = turn.Run(conversationTestContext(), func(_ context.Context, input ChatInput) (ChatOutput, error) {
		_ = bindConversationCharacter(input, idleFixtureCharacter)
		return ChatOutput{Reply: sessionTestReply}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return registry, in, turn.session
}

func ageIdleSession(s *conversationSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastUsed = time.Now().Add(-idleFollowUpDelay)
}

func beginIdleFixture(registry *ConversationSessions, in ChatInput, after uint64) (*ConversationTurn, error) {
	return registry.BeginIdleFollowUp(conversationTestContext(), in.SessionID, after, true, in.DeviceTypeID, idleFixtureCharacter)
}

func TestIdleFollowUpRequiresExistingAuthorizedIdleSession(t *testing.T) {
	registry, in, session := idleSessionFixture(t)
	if _, err := beginIdleFixture(registry, in, 1); err == nil {
		t.Fatal("early event accepted")
	}
	ageIdleSession(session)
	ctx := conversationTestContext()
	for _, request := range []struct {
		ctx       context.Context
		id        string
		after     uint64
		enabled   bool
		device    int64
		character int64
	}{
		{ctx, uuid.NewString(), 1, true, in.DeviceTypeID, idleFixtureCharacter},
		{requestctx.WithUserID(ctx, 99), in.SessionID, 1, true, in.DeviceTypeID, idleFixtureCharacter},
		{requestctx.WithRoleID(ctx, 99), in.SessionID, 1, true, in.DeviceTypeID, idleFixtureCharacter},
		{ctx, in.SessionID, 1, false, in.DeviceTypeID, idleFixtureCharacter},
		{ctx, in.SessionID, 2, true, in.DeviceTypeID, idleFixtureCharacter},
		{ctx, in.SessionID, 1, true, 10, idleFixtureCharacter},
		{ctx, in.SessionID, 1, true, in.DeviceTypeID, 102},
	} {
		if _, err := registry.BeginIdleFollowUp(request.ctx, request.id, request.after, request.enabled, request.device, request.character); err == nil {
			t.Fatal("invalid idle event accepted")
		}
	}
	if len(registry.sessions) != 1 || session.turn != 1 {
		t.Fatal("rejected event changed session state")
	}
}

func TestIdleFollowUpCommitsAssistantOnlyAndConsumesOpportunity(t *testing.T) {
	registry, in, session := idleSessionFixture(t)
	ageIdleSession(session)
	turn, err := beginIdleFixture(registry, in, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := beginIdleFixture(registry, in, 1); err == nil {
		t.Fatal("concurrent idle event accepted")
	}
	_, err = turn.RunWithDelivery(conversationTestContext(), idleFixtureRun, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(session.history) != 3 || session.history[2] != (Message{Role: string(schema.Assistant), Content: idleFixtureReply}) {
		t.Fatalf("idle history=%+v", session.history)
	}
	if session.events[len(session.events)-1].Origin != TurnOriginIdleFollowUp || session.events[len(session.events)-1].Type != sessionTurnDone {
		t.Fatal("idle terminal event not typed")
	}
	ageIdleSession(session)
	if _, err := beginIdleFixture(registry, in, 1); err == nil {
		t.Fatal("duplicate idle opportunity accepted")
	}
	normal, err := registry.Begin(conversationTestContext(), in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = normal.Run(conversationTestContext(), func(_ context.Context, input ChatInput) (ChatOutput, error) {
		input = bindConversationCharacter(input, idleFixtureCharacter)
		if len(input.History) != 3 || input.origin != "" {
			t.Fatalf("normal turn lost proactive context: %+v", input)
		}
		return ChatOutput{Reply: "收到新消息"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ageIdleSession(session)
	next, err := beginIdleFixture(registry, in, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.Run(conversationTestContext(), idleFixtureRun); err != nil {
		t.Fatal(err)
	}
}

func idleFixtureRun(_ context.Context, in ChatInput) (ChatOutput, error) {
	if in.origin != TurnOriginIdleFollowUp || in.Message != "" || in.Remember {
		return ChatOutput{}, errors.New("unexpected idle input")
	}
	_ = bindConversationCharacter(in, idleFixtureCharacter)
	return ChatOutput{Reply: idleFixtureReply}, nil
}

func TestIdleFailureConsumesOpportunityWithoutHistory(t *testing.T) {
	const (
		deliveryScenario = "delivery"
		silentScenario   = "silent completion"
	)
	for _, scenario := range []string{deliveryScenario, "cancel", "wrong character", "memory", "oversized", silentScenario} {
		t.Run(scenario, func(t *testing.T) {
			registry, in, session := idleSessionFixture(t)
			ageIdleSession(session)
			turn, err := beginIdleFixture(registry, in, 1)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(conversationTestContext())
			defer cancel()
			delivered := false
			_, err = turn.RunWithDelivery(ctx, func(_ context.Context, input ChatInput) (ChatOutput, error) {
				character := int64(idleFixtureCharacter)
				if scenario == "wrong character" {
					character++
				}
				_ = bindConversationCharacter(input, character)
				out := ChatOutput{Reply: idleFixtureReply}
				switch scenario {
				case "cancel":
					cancel()
				case "memory":
					out.MemoryQueued = true
				case "oversized":
					out.Reply = strings.Repeat("字", maxIdleFollowUpRunes+1)
				case silentScenario:
					out.Reply = ""
				}
				return out, nil
			}, func() error {
				delivered = true
				if scenario == deliveryScenario {
					return errors.New("terminal delivery failed")
				}
				return nil
			})
			if (err == nil) != (scenario == silentScenario) || delivered != (scenario == silentScenario || scenario == deliveryScenario) {
				t.Fatalf("unexpected completion: delivered=%t err=%v", delivered, err)
			}
			if len(session.history) != 2 || session.characterID != idleFixtureCharacter {
				t.Fatal("unsuccessful follow-up changed history")
			}
			ageIdleSession(session)
			if _, err := beginIdleFixture(registry, in, 1); err == nil {
				t.Fatal("failed event retried")
			}
		})
	}
}
