package devicehttp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const expressionHappy = "happy"

func TestExpressionWithoutMCPCompletesSilentTurn(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, expressionTestReply)
	sid := readExpressionHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	var event deviceEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != "llm" || event.Emotion != expressionHappy || event.SessionID != sid {
		t.Fatalf("expression event=%+v err=%v", event, err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func expressionTestReply(ctx context.Context, in agent.ChatInput, _ func(audio.Chunk) error) (agent.ChatOutput, error) {
	plan := agent.ResolveDeviceSkills(ctx, socketSkillConfig(in.DeviceTypeID))
	ref := "expression:" + expressionHappy
	if len(plan.Skills) != 1 || plan.Skills[0].Reference != ref || plan.MaxControls != 1 || plan.Dispatch == nil {
		return agent.ChatOutput{}, errors.New("unexpected expression plan")
	}
	if err := plan.Dispatch(ref); err != nil {
		return agent.ChatOutput{}, err
	}
	if err := plan.Dispatch(ref); !errors.Is(err, xiaozhi.ErrMCPActionUnavailable) {
		return agent.ChatOutput{}, errors.New("duplicate expression was not blocked")
	}
	return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, DeviceControls: 1}, nil
}

func readExpressionHello(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hello := xiaozhi.Hello{
		Type: testHelloType, Version: xiaozhi.Version, Transport: xiaozhi.Transport,
		Audio:       xiaozhi.AudioParams{Format: xiaozhi.Encoding, SampleRate: xiaozhi.InputRate, Channels: 1, FrameDuration: xiaozhi.FrameDuration},
		Expressions: []string{expressionHappy},
	}
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	var reply xiaozhi.Hello
	if err := conn.ReadJSON(&reply); err != nil || reply.SessionID == "" {
		t.Fatalf("hello=%+v err=%v", reply, err)
	}
	return reply.SessionID
}

func TestExpressionCannotDispatchAfterAbort(t *testing.T) {
	var session deviceCaptureSession
	turn, err := session.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	session.turns.Abort()
	if err := session.dispatchExpression(turn, expressionHappy); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale expression dispatch: %v", err)
	}
}
