package devicehttp

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/require"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const visionWireTool = "get_current_view"

type visionWireModel struct {
	encoded  string
	ordinary bool
}

func (m visionWireModel) Generate(context.Context, []*schema.AgenticMessage, ...model.Option) (*schema.AgenticMessage, error) {
	return nil, errors.New("expected the streaming agent path")
}

func (m visionWireModel) Stream(_ context.Context, messages []*schema.AgenticMessage, options ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	msg := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	if m.encoded == "" || m.ordinary {
		offered := slices.ContainsFunc(model.GetCommonOptions(nil, options...).Tools, func(info *schema.ToolInfo) bool {
			return info.Name == visionWireTool
		})
		if offered != (m.encoded != "") {
			return nil, errors.New("camera tool availability disagrees with the published configuration")
		}
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{Text: "你好。"}))
	} else if last := messages[len(messages)-1]; slices.ContainsFunc(last.ContentBlocks, func(block *schema.ContentBlock) bool { return block.FunctionToolResult != nil }) {
		if !visionWireHasImage(last, m.encoded) {
			return nil, errors.New("camera tool did not deliver the uploaded JPEG")
		}
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{Text: "画面是黑色。"}))
	} else {
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.FunctionToolCall{
			Name: visionWireTool, CallID: "camera-wire", Arguments: "{}",
		}))
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{msg}), nil
}

func visionWireHasImage(message *schema.AgenticMessage, encoded string) bool {
	for _, block := range message.ContentBlocks {
		if result := block.FunctionToolResult; result != nil && result.CallID == "camera-wire" {
			for _, part := range result.Content {
				if img := part.Image; img != nil && img.Base64Data == encoded && img.MIMEType == "image/jpeg" {
					return true
				}
			}
		}
	}
	return false
}

type visionWireConfig struct {
	current func() catalog.PublishedDeviceConfig
}

func (c visionWireConfig) Get(context.Context, int64) (catalog.PublishedDeviceConfig, error) {
	snapshot := c.current()
	snapshot.Character.Name = "测试角色"
	return snapshot, nil
}

func TestVisionWireDeliversJPEGToVoiceAgent(t *testing.T) {
	jpeg := registryJPEG(t)
	encoded := base64.StdEncoding.EncodeToString(jpeg)
	var f *visionWireFixture
	var replies atomic.Int32
	config := visionWireConfig{current: func() catalog.PublishedDeviceConfig { return *f.snapshot.Load() }}
	reply := func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		// The second question exercises an enabled camera without invoking it.
		modelFixture := visionWireModel{ordinary: replies.Add(1) == 2}
		if config.current().Capabilities.Vision.Enabled {
			modelFixture.encoded = encoded
		}
		chat, err := agent.NewChatUsecase(config, nil).WithRuntimeResolver(func(context.Context) (agent.ChatRuntime, error) {
			return agent.ChatRuntime{Model: modelFixture, VisionProvider: agent.VisionCompatible, Tools: agent.NewToolRegistry(nil)}, nil
		}).Snapshot(ctx)
		if err != nil {
			return agent.ChatOutput{}, err
		}
		answer, err := chat.Chat(ctx, in)
		if err != nil {
			return answer, err
		}
		_, err = testReply(ctx, in, emit)
		return answer, err
	}
	f = openVisionWireFixtureWithReply(t, reply)
	hello := readSessionTestHello(t, f.conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true})
	id := hello.SessionID
	f.expectConfig(t, id, 1, false)
	f.apply(2, true)
	f.expectConfig(t, id, 2, true)
	f.uploadJPEG(t, id, "1", jpeg)

	start := xiaozhi.SessionControl{Type: xiaozhi.SessionConversation, State: xiaozhi.SessionStart, SessionID: id, RequestID: "start-camera"}
	assertNegotiatedControl(t, f.conn, start, xiaozhi.SessionStarted)
	assertNegotiatedVoiceReply(t, f.conn, id)
	assertNegotiatedVoiceReply(t, f.conn, id)

	f.apply(3, false)
	f.expectConfig(t, id, 3, false)
	assertNegotiatedVoiceReply(t, f.conn, id)
	assertVisionWireTraces(t, f, encoded)
}

func assertVisionWireTraces(t *testing.T, f *visionWireFixture, encoded string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return len(f.h.traces.list(1)) == 3
	}, time.Second, 10*time.Millisecond, "want three finished voice traces")
	traces := f.h.traces.list(1)
	for i, trace := range traces {
		if want := uint64(len(traces) - i); trace.Turn != want {
			t.Fatalf("trace %d got turn %d, want %d", i, trace.Turn, want)
		}
		if trace.Failure != nil || trace.DownlinkPackets != 2 || trace.DroppedEvents != 0 {
			t.Fatalf("trace %d failed: %+v", i, trace)
		}
		offered := slices.ContainsFunc(trace.Events, func(event agent.ExecutionEvent) bool {
			return event.Kind == "prompt" && event.Phase == "end" && event.VisionToolEnabled
		})
		if want := trace.Turn <= 2; offered != want {
			t.Fatalf("turn %d camera tool offered = %t, want %t", trace.Turn, offered, want)
		}
		reads := 0
		for _, event := range trace.Events {
			if strings.Contains(event.Input+event.Output, encoded[:32]) {
				t.Fatal("JPEG bytes escaped to the trace")
			}
			if event.Vision == nil {
				continue
			}
			if event.Vision.Outcome != traceVisionSuccess {
				t.Fatalf("trace %d got vision outcome %q, want %q", i, event.Vision.Outcome, traceVisionSuccess)
			}
			reads++
		}
		want := 0
		if trace.Turn == 1 {
			want = 1
		}
		if reads != want {
			t.Fatalf("trace %d got %d valid camera reads, want %d", i, reads, want)
		}
	}
}
