package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

type idleModelFixture struct {
	fakeChatModel
	reply string
	calls int
}

func (m *idleModelFixture) Generate(_ context.Context, messages []*schema.AgenticMessage, _ ...model.Option) (*schema.AgenticMessage, error) {
	m.last = messages
	m.calls++
	return testAssistantMessage(m.reply, nil), nil
}

func prepareIdleRuntimeFixture(t *testing.T, reply string) (*IdleFollowUp, *idleModelFixture, *conversationSession) {
	t.Helper()
	registry, in, session := idleSessionFixture(t)
	ageIdleSession(session)
	cfg := continuityConfig()
	// A missing HTTP executor would fail a normal tool resolution. Idle
	// generation must not resolve or advertise this published capability.
	cfg.value.Tools = []domain.Resource{{Kind: domain.ResourceTool, Enabled: true, Provider: domain.HTTPToolProvider, Reference: "missing", Code: "idle_fixture_tool"}}
	dialog := &idleModelFixture{reply: reply}
	chat := NewChatUsecase(cfg, dialog)
	idle, err := chat.PrepareIdleFollowUp(conversationTestContext(), registry, in.SessionID, IdleFollowUpRequest{
		DeviceTypeID: in.DeviceTypeID, AfterTurn: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The prepared execution uses the already admitted immutable snapshot.
	cfg.value.Character.ID++
	return idle, dialog, session
}

func TestIdleRuntimeGeneratesOnceWithoutPreviewOrMemory(t *testing.T) {
	idle, dialog, session := prepareIdleRuntimeFixture(t, idleFixtureReply)
	var delivered ChatOutput
	preview := false
	ctx := WithReplyObserver(conversationTestContext(), func(string) { preview = true })
	out, err := idle.Run(ctx, func(value ChatOutput) error {
		delivered = value
		return nil
	})
	if err != nil || out.Reply != idleFixtureReply || out.SessionTurn != "2" || delivered != out || preview || dialog.calls != 1 || out.MemoryQueued {
		t.Fatalf("idle output=%+v delivered=%+v preview=%t calls=%d err=%v", out, delivered, preview, dialog.calls, err)
	}
	if len(session.history) != 3 || session.history[2].Content != idleFixtureReply {
		t.Fatal("delivered proactive response missing")
	}
	instruction := testMessageText(dialog.last[0])
	event := testMessageText(dialog.last[len(dialog.last)-1])
	if !strings.Contains(instruction, promptcompiler.IdleFollowUpNoop) || !strings.Contains(event, "这不是用户消息") ||
		strings.Contains(instruction, "idle_fixture_tool") || len(dialog.last) != 4 {
		t.Fatal("proactive model request lost origin or capability isolation")
	}
}

func TestIdleRuntimeNoopAndDeliveryFailureDoNotAppendHistory(t *testing.T) {
	for _, scenario := range []struct {
		reply string
		err   error
	}{
		{promptcompiler.IdleFollowUpNoop, nil},
		{idleFixtureReply, errors.New("idle terminal failed")},
		{promptcompiler.IdleFollowUpNoop + "附加文本", errors.New("invalid output")},
	} {
		idle, dialog, session := prepareIdleRuntimeFixture(t, scenario.reply)
		out, err := idle.Run(conversationTestContext(), func(ChatOutput) error { return scenario.err })
		if (err != nil) != (scenario.err != nil) || dialog.calls != 1 || len(session.history) != 2 {
			t.Fatalf("idle result=%+v err=%v history=%+v", out, err, session.history)
		}
		if scenario.err == nil && out.Reply != "" {
			t.Fatal("no-op marker escaped")
		}
	}
}
