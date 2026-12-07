package devicehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/NSObjects/go-speech/audio"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const socketMotionRef = "action:forward"

func socketSkillConfig(deviceTypeID int64) catalog.PublishedDeviceConfig {
	return catalog.PublishedDeviceConfig{
		Version: 1, DeviceType: catalog.DeviceType{ID: deviceTypeID},
		Capabilities: catalog.DeviceTypeCapabilities{SkillIDs: []int64{1, 2}},
		Skills: []catalog.Resource{
			{ID: 1, Kind: catalog.ResourceSkill, Provider: catalog.DeviceSkillProvider, Enabled: true,
				Reference: socketMotionRef, Name: "前进", ToolConfig: `{"tool":"self.otto.action","arguments":{"action":"walk","direction":1}}`},
			{ID: 2, Kind: catalog.ResourceSkill, Provider: catalog.DeviceSkillProvider, Enabled: true,
				Reference: "expression:happy"},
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
	return testReply(ctx, in, emit)
}

// The simulated Agent uses the exact production transport resolver. The
// firmware emulator withholds its action ACK until speech has finished.
func TestDeviceSkillDispatchBeforeVoiceWithoutACK(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, skillTestReply)
	sid := readFirmwareHelloWithMCP(t, conn)
	initializeMCPTestDevice(t, conn, sid)
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"self.otto.action","inputSchema":{"type":"object","properties":{"action":{"type":"string"},"direction":{"type":"integer","minimum":-1,"maximum":1}},"required":["action","direction"]}}]}}`)
	for turn := range 2 {
		sendTestUtterance(t, conn, sid)
		assertReplyEvent(t, conn, sid, sttMessage, "")
		request := readMCPTestRequest(t, conn, sid, "tools/call", uint32(1<<20 + turn))
		if request.Payload.Params.Name != "self.otto.action" ||
			string(request.Payload.Params.Arguments) != `{"action":"walk","direction":1}` {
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
}
