package usecase

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// SpeechTurn provides transport-specific capture and delivery to the shared
// session runtime. ASR, reply, history and cancellation remain one turn.
type SpeechTurn struct {
	Warmup     func(context.Context, int64) func()
	Recognize  func(context.Context) (SpeechRecognition, error)
	Recognized func(SpeechRecognition) error
	Reply      func(context.Context, ChatInput) (ChatOutput, error)
	Deliver    func(ChatOutput) error
}

// BeginVoice reserves an authenticated browser session before recognition.
func (s *ConversationSessions) BeginVoice(ctx context.Context, in ChatInput) (*ConversationTurn, error) {
	if ctx == nil || in.DeviceTypeID <= 0 {
		return nil, apperr.NewBadRequest("invalid voice session")
	}
	in.Message, in.History, in.Perception = "", nil, nil
	return s.reserve(ctx, in)
}

// RunSpeech executes capture, recognition and reply in the same cancellable
// turn. Only a completed reply enters authoritative conversation history.
func (t *ConversationTurn) RunSpeech(ctx context.Context, speech SpeechTurn) (ChatOutput, error) {
	return t.run(ctx, func(runCtx context.Context, in ChatInput) (ChatOutput, error) {
		if speech.Recognize == nil || speech.Reply == nil {
			return ChatOutput{}, apperr.NewBadRequest("invalid speech turn runtime")
		}
		if speech.Warmup != nil {
			stop := speech.Warmup(runCtx, in.DeviceTypeID)
			defer stop()
		}
		result, err := speech.Recognize(runCtx)
		if err != nil {
			return ChatOutput{}, err
		}
		// A provider can return a successful final result concurrently
		// with cancellation. Never promote that result to a new reply.
		if err := runCtx.Err(); err != nil {
			return ChatOutput{}, err
		}
		in.Message, in.Perception = strings.TrimSpace(result.Text), result.Perception
		if err := validateChatInput(runCtx, in); err != nil {
			return ChatOutput{}, err
		}
		t.input = in
		if !t.publish(SessionEvent{Turn: t.number, Type: sessionTurnInput, Message: in.Message}) {
			return ChatOutput{}, context.Canceled
		}
		if speech.Recognized != nil {
			if err := speech.Recognized(result); err != nil {
				return ChatOutput{}, err
			}
		}
		if err := runCtx.Err(); err != nil {
			return ChatOutput{}, err
		}
		return speech.Reply(runCtx, in)
	}, speech.Deliver)
}
