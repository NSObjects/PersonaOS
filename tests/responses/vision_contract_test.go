package responses_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const (
	visionProbeName = "get_current_view"
	visionCallID    = "call_vision_probe"
	visionMime      = "image/jpeg"
	visionReply     = "red square"
	visionMetadata  = "camera frame 16x16"
)

type visionProbeTool struct {
	jpeg  string
	calls atomic.Int32
}

var _ tool.EnhancedInvokableTool = (*visionProbeTool)(nil)

func (v *visionProbeTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: visionProbeName, Desc: "Read the latest camera frame",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}, nil
}

func (v *visionProbeTool) InvokableRun(ctx context.Context, arg *schema.ToolArgument, _ ...tool.Option) (*schema.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var fields map[string]any
	if arg == nil || json.Unmarshal([]byte(arg.Text), &fields) != nil || fields == nil || len(fields) != 0 {
		return nil, errors.New("expected empty vision tool arguments")
	}
	v.calls.Add(1)
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{
		{Type: schema.ToolPartTypeText, Text: visionMetadata},
		{Type: schema.ToolPartTypeImage, Image: &schema.ToolOutputImage{
			MessagePartCommon: schema.MessagePartCommon{Base64Data: &v.jpeg, MIMEType: visionMime},
		}},
	}}, nil
}

func visionJPEGFixture(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

type visionWireContent struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL string `json:"image_url"`
}

type visionWireItem struct {
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	CallID  string          `json:"call_id"`
	Name    string          `json:"name"`
	Content json.RawMessage `json:"content"`
	Output  json.RawMessage `json:"output"`
}

type visionWireRequest struct {
	Store  *bool            `json:"store"`
	Input  []visionWireItem `json:"input"`
	Tools  []visionWireItem `json:"tools"`
	Stream bool             `json:"stream"`
}

// Validate only protocol shape and synthetic fixture bytes. Never print a
// request body or image when a contract assertion fails.
func decodeVisionWire(r *http.Request) (visionWireRequest, error) {
	return decodeVisionWireMode(r, false)
}

func decodeVisionWireMode(r *http.Request, streaming bool) (visionWireRequest, error) {
	var body visionWireRequest
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
		return body, errors.New("expected Responses endpoint")
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return body, errors.New("invalid Responses request")
	}
	if body.Store == nil || *body.Store || body.Stream != streaming {
		return body, errors.New("unexpected store or streaming mode")
	}
	return body, nil
}

func verifyVisionOutput(body visionWireRequest, encoded string) error {
	var callFound, outputFound bool
	for _, item := range body.Input {
		switch item.Type {
		case "function_call":
			callFound = item.CallID == visionCallID && item.Name == visionProbeName
		case "function_call_output":
			var parts []visionWireContent
			if outputFound || item.CallID != visionCallID || json.Unmarshal(item.Output, &parts) != nil {
				return errors.New("invalid native function output or call ID")
			}
			if len(parts) != 2 || parts[0].Type != "input_text" || parts[0].Text != visionMetadata ||
				parts[1].Type != "input_image" || parts[1].ImageURL != "data:"+visionMime+";base64,"+encoded {
				return errors.New("tool image was lost or flattened")
			}
			outputFound = true
		}
	}
	if !callFound || !outputFound {
		return errors.New("missing linked function call and image output")
	}
	return nil
}

const visionFunctionResponse = `{"id":"resp_probe1","object":"response","created_at":1,"model":"fixture","status":"completed","output":[{"type":"function_call","id":"fc_probe","call_id":"call_vision_probe","name":"get_current_view","arguments":"{}","status":"completed"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

const visionTextResponse = `{"id":"resp_probe2","object":"response","created_at":1,"model":"fixture","status":"completed","output":[{"type":"message","id":"msg_probe","role":"assistant","status":"completed","content":[{"type":"output_text","text":"red square","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

func visionFixtureResponse(t *testing.T, w http.ResponseWriter, body string, err error) {
	t.Helper()
	if err != nil {
		t.Logf("fixture rejected request: %s", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, body); err != nil {
		return
	}
}

func newVisionContractModel(t *testing.T, ctx context.Context, serve http.HandlerFunc) model.AgenticModel {
	t.Helper()
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	store, retries := false, 0
	mdl, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey: "synthetic-fixture-key", BaseURL: server.URL, Model: "fixture",
		Store: &store, MaxRetries: &retries, HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return mdl
}

func visionContractText(msg *schema.AgenticMessage) string {
	var text strings.Builder
	if msg != nil {
		for _, block := range msg.ContentBlocks {
			if block != nil && block.AssistantGenText != nil {
				text.WriteString(block.AssistantGenText.Text)
			}
		}
	}
	return text.String()
}

func TestNativeVisionUserImageContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	encoded := visionJPEGFixture(t)
	var calls atomic.Int32
	mdl := newVisionContractModel(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := decodeVisionWire(r)
		if err == nil {
			err = verifyVisionUserImage(body, encoded)
		}
		visionFixtureResponse(t, w, visionTextResponse, err)
	})
	msg, err := mdl.Generate(ctx, []*schema.AgenticMessage{{
		Role: schema.AgenticRoleTypeUser,
		ContentBlocks: []*schema.ContentBlock{
			{Type: schema.ContentBlockTypeUserInputText, UserInputText: &schema.UserInputText{Text: "What color is this?"}},
			{Type: schema.ContentBlockTypeUserInputImage, UserInputImage: &schema.UserInputImage{Base64Data: encoded, MIMEType: visionMime}},
		},
	}})
	if err != nil || calls.Load() != 1 || visionContractText(msg) != visionReply {
		t.Fatalf("native user image contract failed: calls=%d error_type=%T", calls.Load(), err)
	}
}

func verifyVisionUserImage(body visionWireRequest, encoded string) error {
	for _, item := range body.Input {
		if item.Role != "user" {
			continue
		}
		// EasyInputMessage permits text as a JSON string and image content as an array.
		var parts []visionWireContent
		if len(item.Content) == 0 || item.Content[0] == '"' {
			continue
		}
		if err := json.Unmarshal(item.Content, &parts); err != nil {
			return errors.New("invalid user image content array")
		}
		for _, content := range parts {
			if content.Type == "input_image" && content.ImageURL == "data:"+visionMime+";base64,"+encoded {
				return nil
			}
		}
	}
	return errors.New("missing native user image")
}

func TestNativeVisionEnhancedToolContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	camera := &visionProbeTool{jpeg: visionJPEGFixture(t)}
	var calls atomic.Int32
	mdl := newVisionContractModel(t, ctx, func(w http.ResponseWriter, r *http.Request) {
		body, err := decodeVisionWire(r)
		switch calls.Add(1) {
		case 1:
			if err == nil {
				err = verifyVisionToolDefinition(body)
			}
			visionFixtureResponse(t, w, visionFunctionResponse, err)
		case 2:
			if err == nil {
				err = verifyVisionOutput(body, camera.jpeg)
			}
			visionFixtureResponse(t, w, visionTextResponse, err)
		default:
			http.Error(w, "unexpected extra model invocation", http.StatusBadRequest)
		}
	})
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name:          "vision_contract",
		Description:   "Native vision protocol probe",
		Instruction:   "Use the camera tool to answer the question.",
		Model:         mdl,
		MaxIterations: 4,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{camera},
		}},
	})
	if err != nil {
		t.Fatal("construct vision agent")
	}
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent})
	iter := runner.Query(ctx, "What color is the square in the camera?")
	var reply string
	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			t.Fatalf("vision agent execution failed: requests=%d tool_calls=%d error_type=%T", calls.Load(), camera.calls.Load(), event.Err)
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		msg, err := event.Output.MessageOutput.GetMessage()
		if err != nil {
			t.Fatal("read vision agent output")
		}
		if value := visionContractText(msg); value != "" {
			reply = value
		}
	}
	if reply != visionReply || calls.Load() != 2 || camera.calls.Load() != 1 {
		t.Fatal("native enhanced tool loop failed")
	}
}

func verifyVisionToolDefinition(body visionWireRequest) error {
	for _, entry := range body.Tools {
		if entry.Type == "function" && entry.Name == visionProbeName {
			return nil
		}
	}
	return errors.New("missing native camera tool definition")
}
