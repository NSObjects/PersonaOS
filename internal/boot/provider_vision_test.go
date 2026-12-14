package boot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const cameraTestModel = "gpt-4.1"

type cameraConfig struct{}

func (cameraConfig) Get(context.Context, int64) (domain.PublishedDeviceConfig, error) {
	active := domain.PublishedDeviceConfig{Version: 1, Character: domain.Character{Name: "测试角色"}}
	active.DeviceType.HasCamera = true
	active.Capabilities.Vision.Enabled = true
	return active, nil
}

func cameraServer(t *testing.T, calls *atomic.Int32, encoded string, interrupt context.CancelFunc) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body toolProbeRequest
		if json.NewDecoder(r.Body).Decode(&body) != nil || !body.Stream || body.Store == nil || *body.Store {
			t.Error("want streamed stateless request")
			w.WriteHeader(400)
			return
		}
		switch calls.Add(1) {
		case 1:
			if len(body.Tools) != 1 || body.Tools[0].Name != "get_current_view" {
				t.Error("want only the camera tool")
			}
			writeProbeChunks(t, w,
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_camera","name":"get_current_view","arguments":"","status":"in_progress"}}`,
				`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{}"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_camera","name":"get_current_view","arguments":"{}","status":"completed"}}`,
				`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`)
		case 2:
			assertCameraImage(t, body, encoded)
			if interrupt != nil {
				// The second request has consumed the JPEG. Interrupt before
				// the provider can deliver its first text to speech synthesis.
				interrupt()
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
					t.Error("provider request remained live after interruption")
				}
				return
			}
			writeProbeChunks(t, w, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"黑色"}`,
				`{"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[]}}`)
		default:
			w.WriteHeader(400)
		}
	}
}

func assertCameraImage(t *testing.T, body toolProbeRequest, encoded string) {
	t.Helper()
	for _, item := range body.Input {
		if item.Type != "function_call_output" || item.CallID != "call_camera" {
			continue
		}
		var parts []struct {
			Type string `json:"type"`
			URL  string `json:"image_url"`
		}
		if json.Unmarshal(item.Output, &parts) == nil && len(parts) == 2 && parts[0].Type == "input_text" && parts[1].Type == "input_image" && parts[1].URL == "data:image/jpeg;base64,"+encoded {
			return
		}
	}
	t.Error("want correlated native JPEG output")
}

func TestCameraProvider(t *testing.T) {
	const arkModel = "doubao-seed-2-1-pro-260915"
	const arkEndpoint = "https://ark.cn-beijing.volces.com/api/v3"
	for _, tc := range []struct {
		name, model, endpoint string
		want                  agent.VisionProvider
	}{
		{"default", cameraTestModel, "", agent.VisionOpenAI},
		{"official endpoint", "gpt-4o", "https://api.openai.com/v1", agent.VisionOpenAI},
		{"proxy", "gpt-5", "https://api.openai.com.example.org/v1?tenant=private", agent.VisionCompatible},
		{"unsupported", "deepseek-flash", "", ""},
		{"unknown alias", "unknown", "https://api.openai.com/v1", ""},
		{"invalid endpoint", cameraTestModel, "not-a-url", ""},
		{"ark", arkModel, arkEndpoint, agent.VisionArk},
		{"ark without HTTPS", arkModel, "http://ark.cn-beijing.volces.com/api/v3", ""},
		{"ark on another endpoint", arkModel, "https://ark.cn-beijing.volces.com.example.org/api/v3", ""},
		{"ark default endpoint", arkModel, "", ""},
		{"ark unknown model", "ep-unknown", arkEndpoint, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cameraProvider(tc.model, tc.endpoint); got != tc.want {
				t.Fatalf("got provider %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCameraResponsesStream(t *testing.T) {
	t.Run("speech", func(t *testing.T) { checkCameraStream(t, false) })
	t.Run("interrupt after image", func(t *testing.T) { checkCameraStream(t, true) })
}

func checkCameraStream(t *testing.T, interrupt bool) {
	t.Helper()
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(jpegData.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var stop context.CancelFunc
	if interrupt {
		stop = cancel
	}
	var calls atomic.Int32
	server := httptest.NewServer(cameraServer(t, &calls, encoded, stop))
	defer server.Close()
	env := map[string]string{probeLLMAPIKeyEnv: bootFixtureAPIKey, probeLLMModelEnv: cameraTestModel, probeLLMBaseURLEnv: server.URL}
	ctx = agent.WithDeviceReplyProgress(ctx, nil)
	ctx = agent.WithDeviceView(ctx, func(context.Context, uint64, bool) (agent.DeviceView, error) {
		return agent.DeviceView{JPEG: jpegData.Bytes(), Width: 16, Height: 16, ReceivedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}, nil
	})
	chat, err := agent.NewChatUsecase(cameraConfig{}, nil).WithRuntimeResolver(func(ctx context.Context) (agent.ChatRuntime, error) {
		mdl, extra, err := configuredChatModel(ctx, func(k string) string { return env[k] })
		return agent.ChatRuntime{Model: mdl, ModelOptions: extra, VisionProvider: cameraProvider(env[probeLLMModelEnv], server.URL), Tools: agent.NewToolRegistry(nil)}, err
	}).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var observed atomic.Bool
	ctx = agent.WithExecutionObserver(ctx, func(e agent.ExecutionEvent) {
		if strings.Contains(e.Input+e.Output, encoded[:32]) {
			t.Error("unexpected JPEG in trace")
		}
		if e.Vision != nil && e.Vision.Provider == agent.VisionCompatible && strings.Contains(e.Output, "width=16") {
			observed.Store(true)
		}
	})
	var spoken atomic.Bool
	ctx = agent.WithReplyObserver(ctx, func(text string) {
		if strings.TrimSpace(text) != "" {
			spoken.Store(true)
		}
	})
	reply, err := chat.Chat(ctx, agent.ChatInput{DeviceTypeID: 1, Message: "画面是什么颜色？"})
	if calls.Load() != 2 || !observed.Load() {
		t.Fatalf("got calls=%d observed=%v, want two model requests and camera trace", calls.Load(), observed.Load())
	}
	if interrupt {
		if !errors.Is(err, context.Canceled) || spoken.Load() || reply.Reply != "" {
			t.Fatalf("got err=%T spoken=%v calls=%d, want cancellation without late text after camera read", err, spoken.Load(), calls.Load())
		}
		return
	}
	if err != nil || !spoken.Load() || reply.Reply != "黑色" {
		t.Fatalf("got calls=%d observed=%v err=%T, want native camera and streamed reply", calls.Load(), observed.Load(), err)
	}
}
