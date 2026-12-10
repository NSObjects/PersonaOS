package usecase

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// IdleFollowUpRequest carries only admission data, never a prompt or role.
type IdleFollowUpRequest struct {
	DeviceTypeID int64  `json:"device_type_id"`
	AfterTurn    uint64 `json:"after_turn,string"`
	Enabled      bool   `json:"enabled"`
}

// IdleFollowUp is one reserved text-only execution with a pinned configuration.
type IdleFollowUp struct {
	turn   *ConversationTurn
	chat   *ChatUsecase
	active domain.PublishedDeviceConfig
}

// PrepareIdleFollowUp pins the actual published character before atomically
// reserving an existing authenticated web conversation. No model call occurs.
func (u *ChatUsecase) PrepareIdleFollowUp(ctx context.Context, sessions *ConversationSessions, sessionID string, request IdleFollowUpRequest) (*IdleFollowUp, error) {
	if ctx == nil || sessions == nil || !request.Enabled || request.AfterTurn == 0 || request.DeviceTypeID <= 0 {
		return nil, apperr.NewBadRequest("invalid idle follow-up request")
	}
	chat, err := u.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	if chat == nil || chat.configs == nil || chat.model == nil {
		return nil, apperr.New(apperr.ErrInternalServer, "Demo LLM is not configured")
	}
	active, err := chat.configs.Get(ctx, request.DeviceTypeID)
	if err != nil {
		return nil, err
	}
	turn, err := sessions.BeginIdleFollowUp(ctx, sessionID, request.AfterTurn, request.Enabled, request.DeviceTypeID, active.Character.ID)
	if err != nil {
		return nil, err
	}
	// Proactive output must never acquire the normal user turn's execution
	// authority, even when the published device has these capabilities.
	active.Tools, active.Skills, active.KnowledgeBases = nil, nil, nil
	return &IdleFollowUp{turn: turn, chat: chat, active: active}, nil
}

// Run delivers one validated answer (or an empty no-op) before committing it.
// The transport callback owns terminal delivery and must be bounded.
func (p *IdleFollowUp) Run(ctx context.Context, deliver func(ChatOutput) error) (ChatOutput, error) {
	return p.turn.run(ctx, p.generate, deliver)
}

func (p *IdleFollowUp) generate(ctx context.Context, in ChatInput) (ChatOutput, error) {
	if in.origin != TurnOriginIdleFollowUp || in.characterBinding == nil ||
		in.characterBinding.previous != p.active.Character.ID || in.Remember ||
		in.Message != "" || in.spoken || in.deviceControls != nil {
		return ChatOutput{}, apperr.NewConflict("invalid idle follow-up state")
	}
	reply, _, err := p.chat.runChat(ctx, in, p.active, nil)
	if err != nil {
		return ChatOutput{}, err
	}
	reply = strings.TrimSpace(reply)
	if reply == promptcompiler.IdleFollowUpNoop {
		reply = ""
	} else if strings.Contains(reply, promptcompiler.IdleFollowUpNoop) {
		return ChatOutput{}, apperr.NewBadRequest("invalid idle follow-up output")
	}
	return ChatOutput{DeviceTypeID: in.DeviceTypeID, CharacterName: p.active.Character.Name, Reply: reply}, nil
}
