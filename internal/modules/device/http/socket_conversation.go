package devicehttp

import (
	"context"

	"github.com/google/uuid"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

// voiceScope preserves the connection-owned legacy conversation and gates
// V2 voice input on a successfully opened explicit conversation.
func (s *deviceCaptureSession) voiceScope(ctx context.Context) (context.Context, bool) {
	if s.conversationState == nil {
		return ctx, true
	}
	return s.voiceCtx, s.voiceCtx != nil && s.voiceCtx.Err() == nil
}

func (s *deviceCaptureSession) handleSessionControl(ctx context.Context, msg xiaozhi.SessionControl) bool {
	switch msg.Type {
	case xiaozhi.SessionHeartbeat:
		return s.handleHeartbeat(msg)
	case xiaozhi.SessionConversation:
		return s.handleConversation(ctx, msg)
	case xiaozhi.SessionVision:
		if s.visionSync == nil {
			return false
		}
		// An out-of-order ACK is not a voice transport error.
		s.visionSync.Ack(msg)
		return true
	default:
		return false
	}
}

func (s *deviceCaptureSession) handleConversation(ctx context.Context, msg xiaozhi.SessionControl) bool {
	if s.conversationState == nil {
		return false
	}
	ack, change, err := s.conversationState.Apply(msg, uuid.NewString)
	if err != nil {
		return false
	}
	switch change {
	case xiaozhi.ConversationOpened:
		s.openVoiceConversation(ctx, ack.ConversationID)
	case xiaozhi.ConversationClosed:
		s.endVoiceConversation()
	case xiaozhi.ConversationUnchanged:
		// Replay the ACK without touching the runtime.
	}
	// A start ACK is sent before subsequent audio is read. An end ACK is
	// sent after cancellation and transport fencing, not provider cleanup.
	return s.writeJSON(ack) == nil
}

func (s *deviceCaptureSession) openVoiceConversation(ctx context.Context, id string) {
	s.voiceCtx, s.voiceCancel = context.WithCancel(ctx)
	s.actionHistoryAfter.Store(s.turns.LastNumber())
	s.realtime.mu.Lock()
	defer s.realtime.mu.Unlock()
	s.conversation = agent.NewDeviceConversation(id, s.deviceTypeID)
}

func (s *deviceCaptureSession) endVoiceConversation() {
	if s.voiceCancel != nil {
		s.voiceCancel()
	}
	s.voiceCtx, s.voiceCancel = nil, nil
	// Invalidate realtime recognition, the current transport turn and echo
	// state before the end ACK. Workers remain bounded by the existing slots
	// and release them normally, without blocking the socket reader.
	s.resetRealtime(false)
	if s.active != nil {
		s.active.end()
		s.active = nil
	}
	s.realtimeEnabled = false
	s.realtime.mu.Lock()
	defer s.realtime.mu.Unlock()
	s.conversation = nil
	// Do not reset the connection-wide physical action cooldown or RPC IDs.
	// Old receipts retain diagnostic attribution, not new Agent history.
}
