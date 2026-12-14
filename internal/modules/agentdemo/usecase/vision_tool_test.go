package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func freshView() DeviceView {
	return DeviceView{JPEG: []byte("private image"), ReceivedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute), Width: 16, Height: 16}
}

func TestViewRechecksEveryCall(t *testing.T) {
	var reads, checks int
	var events []ViewMetrics
	ctx := WithExecutionObserver(t.Context(), func(e ExecutionEvent) {
		if e.Vision != nil {
			events = append(events, *e.Vision)
		}
	})
	v := &viewTool{provider: VisionCompatible, revision: 3, read: func(_ context.Context, rev uint64, copyImage bool) (DeviceView, error) {
		checks++
		if rev != 3 || checks > 2 {
			return DeviceView{}, errors.New("revoked")
		}
		if copyImage {
			reads++
			return freshView(), nil
		}
		return DeviceView{}, nil
	}}
	for i, want := range []int{2, 2, 1} {
		result, err := v.InvokableRun(ctx, &schema.ToolArgument{Text: emptyToolArguments})
		if err != nil || len(result.Parts) != want || reads != 1 || checks != i+1 {
			t.Fatalf("got reads=%d checks=%d err=%v, want one read and %d checks", reads, checks, err, i+1)
		}
	}
	if len(events) != 3 || events[0].CacheHit || !events[1].CacheHit || events[2].CacheHit || events[2].Outcome != viewUnavailable {
		t.Fatalf("got %+v, want fresh, reused, then rejected with no cache hit", events)
	}
}

func TestViewFailureAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frame  DeviceView
		cancel bool
	}{
		{"unavailable", DeviceView{}, false},
		{"stale", DeviceView{JPEG: []byte("expired")}, false},
		{viewCanceled, freshView(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v := viewTool{read: func(context.Context, uint64, bool) (DeviceView, error) {
				if tc.cancel {
					cancel()
				}
				return tc.frame, nil
			}}
			got, err := v.InvokableRun(ctx, &schema.ToolArgument{Text: emptyToolArguments})
			if tc.cancel {
				if got != nil || !errors.Is(err, context.Canceled) {
					t.Fatalf("got %v want cancellation", err)
				}
			} else if err != nil || len(got.Parts) != 1 || !strings.Contains(got.Parts[0].Text, tc.name) {
				t.Fatalf("got err=%v want %s feedback", err, tc.name)
			}
		})
	}
}

type cameraModel struct {
	fakeChatModel
	ask, offered, received bool
}

func (m *cameraModel) Stream(_ context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	msg := testAssistantMessage("回答", nil)
	if result := firstToolResult(messages[len(messages)-1]); result != nil {
		m.received = result.CallID == "view" && len(result.Content) == 2 && result.Content[1].Image != nil
	} else {
		for _, info := range model.GetCommonOptions(nil, opts...).Tools {
			if info.Name == viewName {
				m.offered = true
				if m.ask {
					msg = testAssistantMessage("", []schema.FunctionToolCall{{Name: viewName, CallID: "view", Arguments: emptyToolArguments}})
				}
			}
		}
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{msg}), nil
}

func TestStreamedViewUsesNativeAgent(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		device, supported, enabled, ask bool
	}{
		{"camera", true, true, true, true},
		{"no camera question", true, true, true, false},
		{"browser", false, true, true, true},
		{"unsupported", true, false, true, true},
		{"disabled", true, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.device {
				ctx = WithDeviceReplyProgress(ctx, nil)
			}
			reads := 0
			ctx = WithDeviceView(ctx, func(context.Context, uint64, bool) (DeviceView, error) { reads++; return freshView(), nil })
			active := domain.PublishedDeviceConfig{Version: 1, Character: domain.Character{Name: "角色"}}
			active.DeviceType.HasCamera = true
			active.Capabilities.Vision.Enabled = tc.enabled
			m := &cameraModel{ask: tc.ask}
			u := NewChatUsecase(&fakeConfigReader{value: active}, m)
			if tc.supported {
				u.visionProvider = VisionOpenAI
			}
			var spoken strings.Builder
			reply, _, err := u.runChat(ctx, ChatInput{DeviceTypeID: 1, Message: "看看"}, active, func(s string) error { spoken.WriteString(s); return nil })
			offered := tc.device && tc.supported && tc.enabled
			if err != nil || reply != "回答" || spoken.String() != reply || m.offered != offered || m.received != (offered && tc.ask) || (reads == 1) != m.received {
				t.Fatalf("got reply=%q spoken=%q offered=%t image=%t reads=%d err=%v want offered=%t image=%t", reply, spoken.String(), m.offered, m.received, reads, err, offered, offered && tc.ask)
			}
		})
	}
}

func TestViewCannotBeConfiguredAsHTTPTool(t *testing.T) {
	registry := NewToolRegistry(map[string]string{httpFixtureEndpoint: "https://example.com"})
	_, err := registry.Resolve(t.Context(), []domain.Resource{{
		Kind: domain.ResourceTool, Provider: domain.HTTPToolProvider, Code: viewName, Reference: httpFixtureEndpoint,
		Description: httpFixtureDescription, ToolConfig: httpFixtureNoArgsConfig, Enabled: true,
	}})
	if err == nil {
		t.Fatal("got configured camera name, want conflict")
	}
}

func TestViewRejectsModelSelectedSource(t *testing.T) {
	checks := 0
	v := &viewTool{read: func(context.Context, uint64, bool) (DeviceView, error) {
		checks++
		return freshView(), nil
	}}
	for _, arg := range []string{"null", "[]", `{"device_id":1}`, `{"url":"file"}`} {
		got, err := v.InvokableRun(t.Context(), &schema.ToolArgument{Text: arg})
		if err != nil || len(got.Parts) != 1 || checks != 0 {
			t.Fatalf("got checks=%d err=%v, want no lookup", checks, err)
		}
	}
}
