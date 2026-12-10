package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	continuityFirstQuestion  = "我第一次做出了木制书架"
	continuitySecondQuestion = "现在给你讲一段新的故事"
	continuityFailedQuestion = "这一轮的回复不会交付"
)

// Session previews enable Eino streaming even for text-only conversations.
type continuityChatModel struct{ fakeChatModel }

func (m *continuityChatModel) Stream(ctx context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{reply}), nil
}

func continuityConfig() *fakeConfigReader {
	return &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 101, Name: "守灯人", Persona: "耐心"},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
}

func assertContinuityMessages(t *testing.T, messages []*schema.AgenticMessage, current string, previous ...string) {
	t.Helper()
	var users []string
	for _, msg := range messages {
		if msg.Role == schema.AgenticRoleTypeUser {
			users = append(users, testMessageText(msg))
		}
	}
	if len(users) != len(previous)+1 {
		t.Fatalf("user messages=%q, want %d", users, len(previous)+1)
	}
	for i, want := range previous {
		if users[i] != want {
			t.Fatalf("history=%q, want %q", users, previous)
		}
	}
	if users[len(users)-1] != current {
		t.Fatalf("current message=%q, want %q", users[len(users)-1], current)
	}
}

func runContinuityChat(t *testing.T, registry *ConversationSessions, in ChatInput, chat *ChatUsecase, wantErr error) {
	t.Helper()
	ctx := conversationTestContext()
	turn, err := registry.Begin(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = turn.Run(ctx, chat.Chat)
	if !errors.Is(err, wantErr) {
		t.Fatalf("turn error=%v, want %v", err, wantErr)
	}
}

func TestRepublishedCharacterDoesNotInheritWebConversationHistory(t *testing.T) {
	registry := NewConversationSessions()
	cfg := continuityConfig()
	dialog := &continuityChatModel{}
	chat := NewChatUsecase(cfg, dialog)
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion}
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message)

	// Editing/reapplying the same character is not a new relationship.
	cfg.value.Character.Revision++
	in.Message = "你还记得刚才的事吗"
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message, continuityFirstQuestion)

	cfg.value.Character.ID = 102
	cfg.value.Character.Name = "新角色"
	in.Message = continuitySecondQuestion
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message)

	in.Message = "我们刚刚聊过什么"
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message, continuitySecondQuestion)

	// There is one current history, not a hidden per-character history store.
	cfg.value.Character.ID = 101
	in.Message = "再次见面"
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message)
}

func TestFailedCharacterSwitchDoesNotCommitWebState(t *testing.T) {
	registry := NewConversationSessions()
	cfg := continuityConfig()
	dialog := &continuityChatModel{}
	chat := NewChatUsecase(cfg, dialog)
	in := ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: continuityFirstQuestion}
	runContinuityChat(t, registry, in, chat, nil)
	cfg.value.Character.ID = 102
	dialog.err = errors.New("model unavailable")
	in.Message = continuityFailedQuestion
	runContinuityChat(t, registry, in, chat, dialog.err)
	assertContinuityMessages(t, dialog.last, in.Message)

	// A failed attempt did not establish a new committed role or its history.
	cfg.value.Character.ID = 101
	dialog.err = nil
	in.Message = "恢复原来的对话"
	runContinuityChat(t, registry, in, chat, nil)
	assertContinuityMessages(t, dialog.last, in.Message, continuityFirstQuestion)
}

func runContinuitySpeech(t *testing.T, ctx context.Context, conversation *DeviceConversation, voice *VoiceUsecase, chat *ChatUsecase, question string, deliveryErr error) {
	t.Helper()
	turn, err := conversation.BeginVoice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := voice.DeviceReplyRuntime(chat)
	_, err = turn.RunSpeech(ctx, SpeechTurn{
		Recognize: func(context.Context) (SpeechRecognition, error) {
			return SpeechRecognition{Text: question}, nil
		},
		Reply: func(runCtx context.Context, in ChatInput) (ChatOutput, error) {
			return reply(runCtx, in, func(audio.Chunk) error { return nil })
		},
		Deliver: func(ChatOutput) error { return deliveryErr },
	})
	if !errors.Is(err, deliveryErr) {
		t.Fatalf("voice result=%v, want %v", err, deliveryErr)
	}
}

func TestDeviceVoiceCharacterSwitchUsesDeliveredHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := continuityConfig()
	release := make(chan struct{})
	close(release)
	dialog := &incrementalModel{release: release}
	chat := NewChatUsecase(cfg, dialog)
	voice := NewVoiceUsecase(cfg, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, nil
	}, audio.Format{})
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	runContinuitySpeech(t, ctx, conversation, voice, chat, continuityFirstQuestion, nil)
	assertContinuityMessages(t, dialog.last, continuityFirstQuestion)

	cfg.value.Character.ID = 102
	deliveryErr := errors.New("terminal delivery not acknowledged")
	runContinuitySpeech(t, ctx, conversation, voice, chat, continuityFailedQuestion, deliveryErr)
	assertContinuityMessages(t, dialog.last, continuityFailedQuestion)
	if conversation.session.characterID != 101 {
		t.Fatal("undelivered role switch was committed")
	}
	runContinuitySpeech(t, ctx, conversation, voice, chat, continuitySecondQuestion, nil)
	assertContinuityMessages(t, dialog.last, continuitySecondQuestion)
	const next = "继续刚才的新故事"
	runContinuitySpeech(t, ctx, conversation, voice, chat, next, nil)
	assertContinuityMessages(t, dialog.last, next, continuitySecondQuestion)
}
