package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// DeviceConversation is a connection-owned conversation using the same
// turn lifecycle as the authenticated web registry. It is never inserted
// into that registry, and never impersonates an administrator.
type DeviceConversation struct {
	id      string
	session *conversationSession
}

// NewDeviceConversation binds a trusted server-side device type and session.
func NewDeviceConversation(id string, deviceTypeID int64) *DeviceConversation {
	return &DeviceConversation{
		id: id,
		session: &conversationSession{
			deviceType: deviceTypeID,
			changed:    make(chan struct{}),
		},
	}
}

// Begin starts a turn from recognized speech. A canceled predecessor must
// finish its cleanup before the next reply uses authoritative history.
// The caller owns the authenticated device connection and capture context.
func (d *DeviceConversation) Begin(ctx context.Context, speech SpeechRecognition) (*ConversationTurn, error) {
	in := ChatInput{
		SessionID: d.id, DeviceTypeID: d.session.deviceType,
		Message: speech.Text, Perception: speech.Perception,
	}
	if err := validateChatInput(ctx, in); err != nil {
		return nil, err
	}
	return d.reserve(ctx, in)
}

// BeginVoice reserves the whole device voice turn before opening ASR.
func (d *DeviceConversation) BeginVoice(ctx context.Context) (*ConversationTurn, error) {
	if ctx == nil || d.session.deviceType <= 0 {
		return nil, apperr.NewBadRequest("invalid voice session")
	}
	return d.reserve(ctx, ChatInput{SessionID: d.id, DeviceTypeID: d.session.deviceType})
}

func (d *DeviceConversation) reserve(ctx context.Context, in ChatInput) (*ConversationTurn, error) {
	for {
		d.session.mu.Lock()
		if !d.session.active {
			// Recheck cancellation before reserving so a stopped generation
			// cannot claim the session after a competing turn has reserved it.
			if err := ctx.Err(); err != nil {
				d.session.mu.Unlock()
				return nil, err
			}
			turn, err := d.session.beginLocked(0, 0, in)
			d.session.mu.Unlock()
			return turn, err
		}
		done := d.session.done
		d.session.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
		}
	}
}
