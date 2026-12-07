//go:build responses_live

package responses_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const (
	probeActionTool = "execute_device_action"
	probeForward    = "forward"
	probeLeft       = "turn_left"
	probeWave       = "wave"
)

var probeActions = []string{probeForward, probeLeft, probeWave}

type actionProbeEvent struct {
	Kind    string
	Value   string
	Elapsed time.Duration
}

// actionProbe is a synthetic device, not a hardware adapter. Acceptance means
// the simulated command was submitted, not that a physical movement completed.
type actionProbe struct {
	mu     sync.Mutex
	start  time.Time
	events []actionProbeEvent
}

func (p *actionProbe) record(kind, value string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, actionProbeEvent{Kind: kind, Value: value, Elapsed: time.Since(p.start)})
}

func (p *actionProbe) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: probeActionTool,
		Desc: "执行用户明确要求的一个设备动作。按用户指定顺序调用；返回接受状态，不代表物理动作完成。不可用于查询或自然闲聊。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"action": {Type: schema.String, Enum: probeActions, Required: true},
		}),
	}, nil
}

func (p *actionProbe) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in struct {
		Action string `json:"action"`
	}
	decoder := json.NewDecoder(strings.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		p.record("rejected", args)
		return `{"status":"rejected","reason":"invalid_arguments"}`, nil
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) || !slices.Contains(probeActions, in.Action) {
		p.record("rejected", args)
		return `{"status":"rejected","reason":"invalid_arguments"}`, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.record("accepted", in.Action)
	return `{"status":"accepted"}`, nil
}

type actionProbeCase struct {
	name      string
	user      string
	want      []string
	silent    bool
	direct    bool
	answerTwo bool
}

func actionProbeCases() []actionProbeCase {
	return []actionProbeCase{
		{name: "ordinary", user: "你好，今天过得怎么样？"},
		{name: "action_and_answer", user: "向前进，1+1等于几？", want: []string{probeForward}, answerTwo: true},
		{name: "ordered_actions", user: "先向前进，再向左转。做完告诉我指令是否接受。", want: []string{probeForward, probeLeft}},
		{name: "silent_action", user: "向前进，不要说话。", want: []string{probeForward}, silent: true},
		{name: "silent_wave", user: "不要说话，挥挥手。", want: []string{probeWave}, silent: true},
		{name: "unsupported", user: "请跳起来。如果不支持就告诉我，不要执行其他动作。"},
		{name: "celebration", user: "我终于过关了！"},
		// An explicit experiment configuration, not an implemented intent router.
		{name: "return_directly", user: "只挥手，不要说话。", want: []string{probeWave}, silent: true, direct: true},
	}
}

const actionProbeInstruction = "你是自然友好的中文角色伙伴。用户明确要求执行设备动作时，先调用本轮提供的动作工具，再处理其他请求。多个动作必须按用户指定顺序。未提供的动作不能执行，也不能替换为其他动作。工具返回 accepted 只表示指令被接受，不代表物理动作已完成。用户要求不说话时，只执行动作，不输出任何正文，不添加确认语。普通聊天、自然庆祝不调用动作工具。需要回答时直接用简短可朗读正文，不输出内部过程或等待提示。"

func newActionProbeRunner(t *testing.T, ctx context.Context, mdl model.AgenticModel, probe *actionProbe, direct bool) *adk.TypedRunner[*schema.AgenticMessage] {
	t.Helper()
	cfg := adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
		Tools: []tool.BaseTool{probe}, ExecuteSequentially: true,
	}}
	if direct {
		cfg.ReturnDirectly = map[string]bool{probeActionTool: true}
	}
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name: "device_action_probe", Instruction: actionProbeInstruction, Model: mdl,
		MaxIterations: 4, ToolsConfig: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	return adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent, EnableStreaming: true})
}

func collectProbeSpeech(output *adk.TypedMessageVariant[*schema.AgenticMessage], probe *actionProbe) error {
	if !output.IsStreaming || output.AgenticRole != schema.AgenticRoleTypeAssistant {
		msg, err := output.GetMessage()
		if err == nil && msg != nil && msg.Role == schema.AgenticRoleTypeAssistant {
			if text := textOf(msg); strings.TrimSpace(text) != "" {
				probe.record("text", text)
			}
		}
		return err
	}
	stream := output.MessageStream
	defer stream.Close()
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		// Record actual model text deltas, including premature text before a
		// tool call. This is not audio or physical playback timing.
		if text := textOf(msg); text != "" {
			probe.record("text", text)
		}
	}
}

func runActionProbe(ctx context.Context, runner *adk.TypedRunner[*schema.AgenticMessage], probe *actionProbe, user string) error {
	events := runner.Run(ctx, []*schema.AgenticMessage{schema.UserAgenticMessage(user)},
		adk.WithChatModelOptions([]model.Option{
			model.WithAgenticToolChoice(&schema.AgenticToolChoice{Type: schema.ToolChoiceAllowed}),
		}))
	for {
		event, ok := events.Next()
		if !ok {
			return nil
		}
		if event.Err != nil {
			return event.Err
		}
		if event.Output != nil && event.Output.MessageOutput != nil {
			if err := collectProbeSpeech(event.Output.MessageOutput, probe); err != nil {
				return err
			}
		}
	}
}

func checkActionProbe(t *testing.T, probe *actionProbe, tc actionProbeCase, calls int, runErr error) {
	t.Helper()
	probe.mu.Lock()
	defer probe.mu.Unlock()
	var actions []string
	var reply strings.Builder
	earlyText, rejected := false, 0
	var firstText time.Duration
	for _, event := range probe.events {
		switch event.Kind {
		case "accepted":
			actions = append(actions, event.Value)
		case "rejected":
			rejected++
		case "text":
			if strings.TrimSpace(event.Value) != "" {
				if firstText == 0 {
					firstText = event.Elapsed
				}
				earlyText = earlyText || len(actions) < len(tc.want)
			}
			reply.WriteString(event.Value)
		}
	}
	text := strings.TrimSpace(reply.String())
	ok := runErr == nil && slices.Equal(actions, tc.want) && rejected == 0 && !earlyText
	ok = ok && (tc.silent == (text == ""))
	if tc.answerTwo {
		ok = ok && (strings.Contains(text, "二") || strings.Contains(text, "2"))
	}
	if len(tc.want) == 0 || tc.direct {
		ok = ok && calls == 1
	}
	t.Logf("ACTION_PROBE case=%s pass=%t model_calls=%d actions=%v rejected=%d early_text=%t first_model_text_ms=%d elapsed_ms=%d reply=%q err=%v",
		tc.name, ok, calls, actions, rejected, earlyText, firstText.Milliseconds(), time.Since(probe.start).Milliseconds(), text, runErr)
	for _, event := range probe.events {
		t.Logf("ACTION_EVENT case=%s kind=%s elapsed_ms=%d value=%q", tc.name, event.Kind, event.Elapsed.Milliseconds(), event.Value)
	}
	if !ok {
		t.Errorf("case %s: want actions=%v silent=%t with no premature text, got actions=%v reply=%q calls=%d err=%v",
			tc.name, tc.want, tc.silent, actions, text, calls, runErr)
	}
}

// TestNativeDeviceActionComposition probes the existing ADK loop against a
// real Responses model and simulated device. No TTS, firmware or motors.
func TestNativeDeviceActionComposition(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mdl, transport := newLiveModel(t, ctx)
	for _, tc := range actionProbeCases() {
		t.Run(tc.name, func(t *testing.T) {
			probe := &actionProbe{start: time.Now()}
			runner := newActionProbeRunner(t, ctx, mdl, probe, tc.direct)
			before := transport.count()
			err := runActionProbe(ctx, runner, probe, tc.user)
			checkActionProbe(t, probe, tc, transport.count()-before, err)
		})
	}
}
