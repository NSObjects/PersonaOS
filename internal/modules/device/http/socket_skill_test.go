package devicehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	socketMotionRef  = "action:raise_hand"
	socketMotionTool = "self.otto.action"
	socketMotionList = `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"self.otto.action","inputSchema":{"type":"object","properties":{"action":{"type":"string"},"direction":{"type":"integer","minimum":-1,"maximum":1},"speed":{"type":"integer","minimum":100,"maximum":3000}},"required":["action","direction","speed"]}}]}}`
)

func socketSkillConfig(deviceTypeID int64) catalog.PublishedDeviceConfig {
	return catalog.PublishedDeviceConfig{
		Version:      1,
		DeviceType:   catalog.DeviceType{ID: deviceTypeID},
		Capabilities: catalog.DeviceTypeCapabilities{SkillIDs: []int64{1, 2}},
		Skills: []catalog.Resource{
			{
				ID:         1,
				Kind:       catalog.ResourceSkill,
				Provider:   catalog.DeviceSkillProvider,
				Enabled:    true,
				Reference:  socketMotionRef,
				Name:       "举手",
				ToolConfig: `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1,"speed":1000}}`,
			},
			{
				ID:        2,
				Kind:      catalog.ResourceSkill,
				Provider:  catalog.DeviceSkillProvider,
				Enabled:   true,
				Reference: "expression:happy",
			},
		},
	}
}

func skillTestReply(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
	plan := agent.ResolveDeviceSkills(ctx, socketSkillConfig(in.DeviceTypeID))
	if len(plan.Skills) != 1 || plan.Skills[0].Reference != socketMotionRef || plan.Dispatch == nil {
		return agent.ChatOutput{}, fmt.Errorf("unexpected skill plan: %v", plan.Skills)
	}
	if err := plan.Dispatch("action:unapproved"); !errors.Is(err, xiaozhi.ErrMCPActionUnavailable) {
		return agent.ChatOutput{}, errors.New("unapproved action was not rejected")
	}
	if err := plan.Dispatch(socketMotionRef); err != nil {
		return agent.ChatOutput{}, err
	}
	if err := plan.Dispatch(socketMotionRef); !errors.Is(err, xiaozhi.ErrMCPActionUnavailable) {
		return agent.ChatOutput{}, errors.New("same-turn duplicate action was not blocked")
	}
	return testReply(ctx, in, emit)
}

// The simulated Agent uses the exact production transport resolver. The
// firmware emulator withholds its action ACK until speech has finished.
func TestDeviceSkillDispatchBeforeVoiceWithoutACK(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, skillTestReply)
	sid := readFirmwareHelloWithMCP(t, conn)
	initializeMCPTestDevice(t, conn, sid)
	writeMCPTestResponse(t, conn, sid, socketMotionList)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	request := readMCPTestRequest(t, conn, sid, "tools/call", uint32(1<<20))
	if request.Payload.Params.Name != socketMotionTool ||
		string(request.Payload.Params.Arguments) != `{"action":"hands_up","direction":1,"speed":1000}` {
		t.Fatalf("unexpected action request: %+v", request)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": request.Payload.ID,
		"result": json.RawMessage(`{"content":[{"type":"text","text":"true"}],"isError":false}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	writeMCPTestResponse(t, conn, sid, string(payload))
}

func TestDeviceSkillResolverRejectsUnavailableAndStaleTurn(t *testing.T) {
	var s deviceCaptureSession
	s.deviceTypeID = 2
	t.Cleanup(s.turns.Close)
	turn, err := s.turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resolve := s.skillResolver(turn)
	active := socketSkillConfig(s.deviceTypeID)
	if plan := resolve(active); len(plan.Skills) != 0 || plan.Dispatch != nil {
		t.Fatal("incomplete discovery exposed a Skill")
	}
	s.mcpDirectory.Store(&mcpDirectory{tools: map[string]xiaozhi.MCPTool{
		socketMotionTool: {
			Name:        socketMotionTool,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string"},"direction":{"type":"integer"},"speed":{"type":"integer"}}}`),
		},
	}})
	plan := resolve(active)
	if len(plan.Skills) != 1 || plan.Dispatch == nil {
		t.Fatalf("unexpected plan: %+v", plan.Skills)
	}
	s.turns.Abort()
	if err := plan.Dispatch(socketMotionRef); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale dispatch error=%v", err)
	}
	if plan := resolve(active); len(plan.Skills) != 0 {
		t.Fatal("stale turn resolved a new plan")
	}
}

func TestDeviceActionWindowDoesNotTreatACKAsCompletion(t *testing.T) {
	var window deviceActionWindow
	now := time.Unix(100, 0)
	if !window.allows(1, now) {
		t.Fatal("first action blocked")
	}
	window.record(1, now)
	if window.allows(1, now.Add(2*demoActionInterval)) || window.allows(2, now.Add(time.Millisecond)) {
		t.Fatal("same-turn repeat or burst allowed")
	}
	if !window.allows(2, now.Add(demoActionInterval)) {
		t.Fatal("later turn blocked")
	}
}

func TestSilentDeviceActionCompletesAndNextTurnSpeaks(t *testing.T) {
	first := make(chan struct{}, 1)
	first <- struct{}{}
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		if len(in.History) != 0 {
			return agent.ChatOutput{}, errors.New("silent action polluted dialogue history")
		}
		select {
		case <-first:
			plan := agent.ResolveDeviceSkills(ctx, socketSkillConfig(in.DeviceTypeID))
			if plan.MaxControls != 1 || plan.Dispatch == nil {
				return agent.ChatOutput{}, errors.New("missing device action budget")
			}
			if err := plan.Dispatch(socketMotionRef); err != nil {
				return agent.ChatOutput{}, err
			}
			return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, DeviceControls: 1}, nil
		default:
			return testReply(ctx, in, emit)
		}
	})
	sid := readFirmwareHelloWithMCP(t, conn)
	initializeMCPTestDevice(t, conn, sid)
	writeMCPTestResponse(t, conn, sid, socketMotionList)

	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	readMCPTestRequest(t, conn, sid, "tools/call", uint32(1<<20))
	// No TTS start or binary audio may precede the terminal stop.
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)

	// The firmware has not acknowledged the first action. Neither ACK
	// nor audio should be required to release a successfully submitted turn.
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}
