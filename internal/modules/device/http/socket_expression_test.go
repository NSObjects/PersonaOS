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

const (
	expressionHappy = "happy"
	expressionEvent = "llm"
)

func TestExpressionWithoutMCPCompletesSilentTurn(t *testing.T) {
	conn, handler := connectedTestDevice(t, simulateRecognition, expressionTestReply)
	sid := readExpressionHello(t, conn, false)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	var event deviceEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != expressionEvent || event.Emotion != expressionHappy || event.SessionID != sid {
		t.Fatalf("expression event=%+v err=%v", event, err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		traces := handler.RecentTraces(7)
		if len(traces) != 0 {
			trace := traces[0]
			if len(trace.Controls) != 1 || len(trace.Actions) != 0 ||
				trace.Controls[0].Reference != "expression:"+expressionHappy ||
				trace.Controls[0].Status != controlSent || trace.Controls[0].RPCID != 0 {
				t.Fatalf("silent expression trace=%+v", trace)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("silent expression trace was not completed")
}

func expressionTestReply(ctx context.Context, in agent.ChatInput, _ func(audio.Chunk) error) (agent.ChatOutput, error) {
	plan := agent.ResolveDeviceSkills(ctx, socketSkillConfig(in.DeviceTypeID))
	ref := "expression:" + expressionHappy
	if len(plan.Skills) != 1 || plan.Skills[0].Reference != ref || plan.Dispatch == nil {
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

func readExpressionHello(t *testing.T, conn *websocket.Conn, mcp bool) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hello := xiaozhi.Hello{
		Type: testHelloType, Version: xiaozhi.Version, Transport: xiaozhi.Transport,
		Audio:       xiaozhi.AudioParams{Format: xiaozhi.Encoding, SampleRate: xiaozhi.InputRate, Channels: 1, FrameDuration: xiaozhi.FrameDuration},
		Features:    &xiaozhi.HelloFeatures{MCP: mcp},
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
	if err := session.dispatchExpression(turn, "expression:"+expressionHappy, expressionHappy); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale expression dispatch: %v", err)
	}
}

func TestCombinedActionExpressionAndVoiceWithoutACK(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, combinedControlTestReply)
	sid := readExpressionHello(t, conn, true)
	initializeMCPTestDevice(t, conn, sid)
	writeMCPTestResponse(t, conn, sid, socketMotionList)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	readMCPTestRequest(t, conn, sid, "tools/call", uint32(1<<20))
	var event deviceEvent
	if err := conn.ReadJSON(&event); err != nil || event.Type != expressionEvent || event.Emotion != expressionHappy || event.SessionID != sid {
		t.Fatalf("combined expression=%+v err=%v", event, err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func combinedControlTestReply(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
	plan := agent.ResolveDeviceSkills(ctx, socketSkillConfig(in.DeviceTypeID))
	if len(plan.Skills) != 2 || plan.Dispatch == nil {
		return agent.ChatOutput{}, errors.New("missing combined device capabilities")
	}
	for _, ref := range []string{socketMotionRef, "expression:" + expressionHappy} {
		if err := plan.Dispatch(ref); err != nil {
			return agent.ChatOutput{}, err
		}
		if err := plan.Dispatch(ref); !errors.Is(err, xiaozhi.ErrMCPActionUnavailable) {
			return agent.ChatOutput{}, errors.New("duplicate combined control was not blocked")
		}
	}
	return testReply(ctx, in, emit)
}
