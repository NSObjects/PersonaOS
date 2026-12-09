package usecase

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

type greetingConfigReader struct {
	active domain.PublishedDeviceConfig
}

func (r greetingConfigReader) Get(context.Context, int64) (domain.PublishedDeviceConfig, error) {
	return r.active, nil
}

func greetingUsecaseFixture() *ChatUsecase {
	return NewChatUsecase(greetingConfigReader{active: domain.PublishedDeviceConfig{
		Character: domain.Character{Name: "Keeper", Profile: &domain.CharacterProfile{
			Greetings: []string{"first greeting", "second greeting"},
		}},
	}}, nil)
}

func TestExplicitGreetingIsIdempotentAndNotHistory(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	u := greetingUsecaseFixture()
	id := uuid.NewString()
	for range 2 {
		out, err := u.InitializeGreeting(ctx, registry, id, GreetingInput{DeviceTypeID: 9})
		if err != nil || out.Greeting != "first greeting" || out.CharacterName != "Keeper" {
			t.Fatalf("greeting: %+v %v", out, err)
		}
	}
	batch, err := registry.Read(ctx, id, 0)
	if err != nil || len(batch.Events) != 1 || batch.Events[0].Type != sessionGreeting || batch.Events[0].Turn != 0 {
		t.Fatalf("greeting event: %+v %v", batch, err)
	}
	turn, err := registry.Begin(ctx, ChatInput{DeviceTypeID: 9, SessionID: id, Message: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.number != 1 || len(turn.input.History) != 0 {
		t.Fatal("greeting created synthetic history")
	}
	if _, err := turn.Run(ctx, func(context.Context, ChatInput) (ChatOutput, error) {
		return ChatOutput{Reply: "reply"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := u.InitializeGreeting(ctx, registry, id, GreetingInput{DeviceTypeID: 9}); err == nil {
		t.Fatal("late greeting accepted")
	}
}

func TestGreetingActorAndDeviceBinding(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	u := greetingUsecaseFixture()
	id := uuid.NewString()
	if _, err := u.InitializeGreeting(ctx, registry, id, GreetingInput{DeviceTypeID: 9}); err != nil {
		t.Fatal(err)
	}
	for _, other := range []context.Context{context.Background(), requestctx.WithUserID(ctx, 99), requestctx.WithRoleID(ctx, 99)} {
		if _, err := u.InitializeGreeting(other, registry, id, GreetingInput{DeviceTypeID: 9}); err == nil {
			t.Fatal("cross-actor greeting accepted")
		}
	}
	if _, err := u.InitializeGreeting(ctx, registry, id, GreetingInput{DeviceTypeID: 10}); err == nil {
		t.Fatal("cross-device greeting accepted")
	}
}

func TestGreetingWithoutProfileAndOrdinaryConversation(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	u := NewChatUsecase(greetingConfigReader{active: domain.PublishedDeviceConfig{
		Character: domain.Character{Name: "Legacy"},
	}}, nil)
	id := uuid.NewString()
	out, err := u.InitializeGreeting(ctx, registry, id, GreetingInput{DeviceTypeID: 9})
	if err != nil || out.Greeting != "" {
		t.Fatalf("legacy greeting: %+v %v", out, err)
	}
	turn, err := registry.Begin(ctx, ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.number != 1 || len(turn.session.events) != 1 || turn.session.events[0].Type != sessionTurnStart {
		t.Fatal("ordinary turn generated a greeting")
	}
}
