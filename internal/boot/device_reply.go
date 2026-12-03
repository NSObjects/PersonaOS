package boot

import (
	"context"

	"github.com/NSObjects/go-speech/audio"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

func deviceReplyRuntime(chat *agent.ChatUsecase, voice *agent.VoiceUsecase) func(context.Context, agent.ChatInput, func(audio.Chunk) error) (agent.ChatOutput, error) {
	return func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		chatSnapshot, err := chat.Snapshot(ctx)
		if err != nil {
			return agent.ChatOutput{}, err
		}
		voiceSnapshot, release, err := voice.Snapshot(ctx)
		if err != nil {
			return agent.ChatOutput{}, err
		}
		defer release()
		// Device credentials are not administrator memory identities.
		in.Remember = false
		return voiceSnapshot.StreamReply(ctx, chatSnapshot, in, emit)
	}
}
