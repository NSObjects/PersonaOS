package usecase

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

// TurnOrigin is server-owned. The empty value denotes ordinary user input.
type TurnOrigin string

const (
	// TurnOriginIdleFollowUp identifies a single explicitly enabled idle event.
	TurnOriginIdleFollowUp TurnOrigin = "idle_follow_up"
	idleFollowUpDelay                 = 60 * time.Second
	maxIdleFollowUpRunes              = 200
)

// BeginIdleFollowUp reserves an opportunity in an existing authenticated web
// session. deviceTypeID and characterID must come from the pinned published
// configuration, never from a client-supplied character or event prompt.
// afterTurn is the completed user turn observed by the requesting page.
// The caller must run the reserved turn immediately, as with Begin.
func (s *ConversationSessions) BeginIdleFollowUp(ctx context.Context, sessionID string, afterTurn uint64, enabled bool, deviceTypeID, characterID int64) (*ConversationTurn, error) {
	if ctx == nil || !enabled || afterTurn == 0 || deviceTypeID <= 0 || characterID <= 0 {
		return nil, apperr.NewBadRequest("invalid idle follow-up request")
	}
	id, err := uuid.Parse(sessionID)
	if err != nil || id == uuid.Nil {
		return nil, apperr.NewBadRequest("invalid idle follow-up session")
	}
	owner, role := requestctx.GetUserID(ctx), requestctx.GetRoleID(ctx)
	if owner <= 0 || role <= 0 {
		return nil, apperr.NewUnauthorized()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	session := s.sessions[id]
	if session == nil {
		return nil, apperr.NewNotFound("conversation session")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.owner != owner || session.role != role {
		return nil, apperr.NewNotFound("conversation session")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !session.idleFollowUpEligible(afterTurn, deviceTypeID, characterID, time.Now()) {
		return nil, apperr.NewConflict("idle follow-up is no longer eligible")
	}
	// Incrementing the existing turn number consumes the opportunity even
	// if the proactive turn fails. Only a new completed user turn rearms it.
	return session.beginLocked(owner, role, ChatInput{
		DeviceTypeID: deviceTypeID, SessionID: id.String(), origin: TurnOriginIdleFollowUp,
	})
}

// idleFollowUpEligible requires the session lock. Observer reads do not
// refresh lastUsed; the terminal user event is the relevant idle boundary.
func (s *conversationSession) idleFollowUpEligible(afterTurn uint64, deviceTypeID, characterID int64, now time.Time) bool {
	return !s.active && s.deviceType == deviceTypeID && s.characterID == characterID &&
		s.lastUserTurn == afterTurn && s.turn == afterTurn && len(s.history) >= 2 &&
		now.Sub(s.lastUsed) >= idleFollowUpDelay && now.Sub(s.lastUsed) <= sessionIdleTimeout
}

// validateIdleCompletion rejects a mismatched runtime binding before terminal
// delivery. The future Agent entry point must also check before generation.
func validateIdleCompletion(in ChatInput, out ChatOutput) error {
	binding := in.characterBinding
	if binding == nil || !binding.resolved || binding.current != binding.previous ||
		in.Remember || out.MemoryQueued || out.DeviceControls != 0 ||
		!utf8.ValidString(out.Reply) || utf8.RuneCountInString(strings.TrimSpace(out.Reply)) > maxIdleFollowUpRunes {
		return apperr.NewConflict("invalid idle follow-up completion")
	}
	return nil
}
