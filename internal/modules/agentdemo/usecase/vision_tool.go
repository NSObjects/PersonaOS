package usecase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	viewUnavailable = "unavailable"
	viewStale       = "stale"
	viewCanceled    = "canceled"
	viewName        = "get_current_view"
)

// VisionProvider names a supported Responses endpoint class. Trace data
// must not contain a configured URL, tenant name or credential.
type VisionProvider string

const (
	// VisionOpenAI identifies the default OpenAI API endpoint.
	VisionOpenAI VisionProvider = "openai"
	// VisionArk identifies the official Volcengine Ark Responses endpoint.
	VisionArk VisionProvider = "ark"
	// VisionCompatible identifies another Responses-compatible endpoint.
	VisionCompatible VisionProvider = "responses_compatible"
)

func (p VisionProvider) supported() bool {
	return p == VisionOpenAI || p == VisionArk || p == VisionCompatible
}

// DeviceView contains one authorized JPEG with server-controlled freshness.
type DeviceView struct {
	JPEG                  []byte
	Width, Height         int
	ReceivedAt, ExpiresAt time.Time
	Stale                 bool
}

// ViewReader checks the pinned revision and optionally copies the latest JPEG.
type ViewReader func(ctx context.Context, revision uint64, copyImage bool) (DeviceView, error)

type deviceViewKey struct{}

// WithDeviceView supplies a negotiated socket's reader without exposing IDs to the model.
func WithDeviceView(ctx context.Context, reader ViewReader) context.Context {
	return context.WithValue(ctx, deviceViewKey{}, reader)
}

func (u *ChatUsecase) deviceViewTool(ctx context.Context, active domain.PublishedDeviceConfig) *viewTool {
	read, ok := ctx.Value(deviceViewKey{}).(ViewReader)
	if !ok || !u.visionProvider.supported() || !IsDeviceReply(ctx) || read == nil || !active.DeviceType.HasCamera || !active.Capabilities.Vision.Enabled || active.Version <= 0 {
		return nil
	}
	return &viewTool{provider: u.visionProvider, read: read, revision: uint64(active.Version)}
}

// ViewMetrics is the bounded camera metadata retained after trace redaction.
type ViewMetrics struct {
	Provider VisionProvider `json:"provider"`
	CacheHit bool           `json:"cache_hit"`
	Width    int            `json:"width"`
	Height   int            `json:"height"`
	Bytes    int            `json:"bytes"`
	AgeMS    int64          `json:"age_ms"`
	Outcome  string         `json:"outcome"`
}

// Valid allows only server-defined outcomes into a device trace.
func (m ViewMetrics) Valid() bool {
	if !m.Provider.supported() {
		return false
	}
	switch m.Outcome {
	case "ok", viewUnavailable, viewStale, viewCanceled:
		return true
	}
	return false
}

type viewTool struct {
	provider VisionProvider
	read     ViewReader
	revision uint64
	// Parallel tool calls share one read attempt and cannot bypass reauthorization.
	mu        sync.Mutex
	attempted bool
	frame     DeviceView
}

func (*viewTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: viewName, Desc: "仅用于当前画面问题。读取本设备最近一帧，不拍照。空参数，普通对话不要调用。", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{})}, nil
}

func viewFeedback(code string) *schema.ToolResult {
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: fmt.Sprintf(`{"error":"%s"}`, code)}}}
}

func (v *viewTool) InvokableRun(ctx context.Context, arg *schema.ToolArgument, _ ...tool.Option) (*schema.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if arg == nil || json.Unmarshal([]byte(arg.Text), &fields) != nil || fields == nil || len(fields) > 0 {
		return viewFeedback("invalid_arguments"), nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stage := startExecutionStage(ctx, "vision", viewName, "")
	cached := len(v.frame.JPEG) > 0
	metrics := &ViewMetrics{Provider: v.provider, Outcome: viewUnavailable}
	stage.event.Vision = metrics
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	frame, err := v.read(readCtx, v.revision, !v.attempted)
	if !v.attempted && err == nil {
		v.frame = frame
	}
	v.attempted = true
	if ctx.Err() != nil {
		metrics.Outcome = viewCanceled
		stage.finish("", ctx.Err())
		return nil, ctx.Err()
	}
	if err != nil || readCtx.Err() != nil {
		v.frame = DeviceView{}
		stage.finish(viewUnavailable, nil)
		return viewFeedback(viewUnavailable), nil
	}
	f := v.frame
	now := time.Now()
	if f.Stale || (len(f.JPEG) > 0 && !now.Before(f.ExpiresAt)) {
		metrics.Outcome = viewStale
		stage.finish(viewStale, nil)
		return viewFeedback(viewStale), nil
	}
	if len(f.JPEG) == 0 {
		stage.finish(viewUnavailable, nil)
		return viewFeedback(viewUnavailable), nil
	}
	metrics.Outcome = "ok"
	metrics.CacheHit = cached
	metrics.Width, metrics.Height, metrics.Bytes = f.Width, f.Height, len(f.JPEG)
	metrics.AgeMS = now.Sub(f.ReceivedAt).Milliseconds()
	detail := fmt.Sprintf("source=camera width=%d height=%d bytes=%d age_ms=%d received_at=%s", f.Width, f.Height, len(f.JPEG), metrics.AgeMS, f.ReceivedAt.UTC().Format(time.RFC3339Nano))
	encoded := base64.StdEncoding.EncodeToString(f.JPEG)
	stage.finish(detail, nil)
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{
		{Type: schema.ToolPartTypeText, Text: detail},
		{Type: schema.ToolPartTypeImage, Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &encoded, MIMEType: "image/jpeg"}}},
	}}, nil
}
