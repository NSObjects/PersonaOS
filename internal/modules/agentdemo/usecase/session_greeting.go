package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

// GreetingInput specifies the published device type, never caller-authored text.
type GreetingInput struct {
	DeviceTypeID int64 `json:"device_type_id"`
}

// GreetingOutput is authored opening content, not a model-generated reply.
type GreetingOutput struct {
	CharacterName string `json:"character_name"`
	Greeting      string `json:"greeting"`
}

// InitializeGreeting explicitly initializes a web session without loading a
// model, synthesizing audio, or creating a synthetic user/assistant exchange.
func (u *ChatUsecase) InitializeGreeting(ctx context.Context, sessions *ConversationSessions, sessionID string, in GreetingInput) (GreetingOutput, error) {
	id, err := uuid.Parse(sessionID)
	if err != nil || id == uuid.Nil || in.DeviceTypeID <= 0 {
		return GreetingOutput{}, apperr.NewBadRequest("invalid greeting session")
	}
	owner, role := requestctx.GetUserID(ctx), requestctx.GetRoleID(ctx)
	if owner <= 0 || role <= 0 {
		return GreetingOutput{}, apperr.NewUnauthorized()
	}
	if u == nil || u.configs == nil || sessions == nil {
		return GreetingOutput{}, apperr.New(apperr.ErrInternalServer, "greeting runtime is not configured")
	}
	active, err := u.configs.Get(ctx, in.DeviceTypeID)
	if err != nil {
		return GreetingOutput{}, err
	}
	if err := ctx.Err(); err != nil {
		return GreetingOutput{}, err
	}
	return sessions.initializeGreeting(id, owner, role, in.DeviceTypeID, configuredGreeting(active.Character))
}

func configuredGreeting(character domain.Character) GreetingOutput {
	out := GreetingOutput{CharacterName: character.Name}
	if character.Profile != nil && len(character.Profile.Greetings) > 0 {
		out.Greeting = character.Profile.Greetings[0]
	}
	return out
}

func (s *ConversationSessions) initializeGreeting(id uuid.UUID, owner, role, deviceType int64, greeting GreetingOutput) (GreetingOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	session, err := s.getOrCreateLocked(id, owner, role, deviceType)
	if err != nil {
		return GreetingOutput{}, err
	}
	return session.initializeGreeting(owner, role, deviceType, greeting)
}

func (s *conversationSession) initializeGreeting(owner, role, deviceType int64, greeting GreetingOutput) (GreetingOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != owner || s.role != role {
		return GreetingOutput{}, apperr.NewNotFound("conversation session")
	}
	if s.deviceType != deviceType || s.active || s.turn > 0 {
		return GreetingOutput{}, apperr.NewConflict("greeting is only available before the first turn")
	}
	if s.greeting != nil {
		return *s.greeting, nil
	}
	s.greeting = &greeting
	s.lastUsed = time.Now()
	if greeting.Greeting != "" {
		s.publish(SessionEvent{Type: sessionGreeting, Message: greeting.Greeting})
	}
	return greeting, nil
}
