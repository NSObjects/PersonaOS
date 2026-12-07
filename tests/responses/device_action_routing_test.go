//go:build responses_live

package responses_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const (
	actionBatchTool  = "dispatch_device_actions"
	actionSilentTool = "dispatch_silent_device_actions"
	maxProbeBatch    = 4
)

// Both tools share exactly the same simulated executor. Only their ADK
// continuation semantics differ; no case-specific intent router is used.
type actionBatchProbe struct {
	probe  *actionProbe
	silent bool
}

func (p *actionBatchProbe) Info(context.Context) (*schema.ToolInfo, error) {
	name := actionBatchTool
	desc := "按顺序下发用户明确要求的全部设备动作。用户还有问题、要求反馈或需要继续对话时使用。动作列表保持用户指定顺序。"
	if p.silent {
		name = actionSilentTool
		desc = "仅当用户明确要求不说话且没有其他需要回答的请求时使用。按顺序下发全部动作，调用后直接结束本轮，不再生成回复。"
	}
	return &schema.ToolInfo{
		Name: name, Desc: desc,
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"actions": {Type: schema.Array, Required: true, ElemInfo: &schema.ParameterInfo{Type: schema.String, Enum: probeActions}},
		}),
	}, nil
}

func decodeProbeBatch(args string) ([]string, error) {
	var input struct {
		Actions []string `json:"actions"`
	}
	decoder := json.NewDecoder(strings.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing input")
	}
	if len(input.Actions) == 0 || len(input.Actions) > maxProbeBatch {
		return nil, errors.New("invalid batch size")
	}
	for _, action := range input.Actions {
		if !slices.Contains(probeActions, action) {
			return nil, errors.New("unsupported action")
		}
	}
	return input.Actions, nil
}

func (p *actionBatchProbe) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := actionBatchTool
	if p.silent {
		name = actionSilentTool
	}
	p.probe.record("route", name)
	actions, err := decodeProbeBatch(args)
	if err != nil {
		p.probe.record("rejected", args)
		return `{"status":"rejected","reason":"invalid_arguments"}`, nil
	}
	// Validate the entire batch before recording any side effect.
	for _, action := range actions {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		p.probe.record("accepted", action)
	}
	return `{"status":"accepted"}`, nil
}

const routingInstruction = "你是自然友好的中文角色伙伴。普通闲聊、自然庆祝不调用动作工具。用户明确要求动作时，先通过本轮提供的工具一次下发全部动作，保持指定顺序，不得执行未授权动作，也不得用其他动作替代。需要回答问题、确认或继续对话时使用 dispatch_device_actions；仅当用户明确要求静默且无其他需要回复的请求时，使用 dispatch_silent_device_actions，直接结束本轮。二者不得同时调用。工具返回 accepted 只表示指令被接受，不代表物理动作完成。回复用简短可朗读正文，不输出内部过程或等待提示。"

func newRoutingProbeRunner(t *testing.T, ctx context.Context, mdl model.AgenticModel, probe *actionProbe) *adk.TypedRunner[*schema.AgenticMessage] {
	t.Helper()
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name: "device_action_routing_probe", Instruction: routingInstruction, Model: mdl,
		MaxIterations: 4,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{
				Tools: []tool.BaseTool{&actionBatchProbe{probe: probe}, &actionBatchProbe{probe: probe, silent: true}},
				ExecuteSequentially: true,
			},
			ReturnDirectly: map[string]bool{actionSilentTool: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent, EnableStreaming: true})
}

func assertProbeRouting(t *testing.T, probe *actionProbe, tc actionProbeCase, calls int) {
	t.Helper()
	probe.mu.Lock()
	defer probe.mu.Unlock()
	var routes []string
	for _, event := range probe.events {
		if event.Kind == "route" {
			routes = append(routes, event.Value)
		}
	}
	var want []string
	wantCalls := 1
	if len(tc.want) > 0 {
		if tc.silent {
			want = []string{actionSilentTool}
		} else {
			want = []string{actionBatchTool}
			wantCalls = 2
		}
	}
	t.Logf("ROUTING_PROBE case=%s routes=%v model_calls=%d want_calls=%d", tc.name, routes, calls, wantCalls)
	if !slices.Equal(routes, want) || calls != wantCalls {
		t.Errorf("route=%v want=%v calls=%d want=%d", routes, want, calls, wantCalls)
	}
}

// TestNativeDeviceActionRouting compares the same baseline cases using two
// continuation modes available to the model on every turn. It also requires
// a single ordered batch for multiple actions, not separate model iterations.
func TestNativeDeviceActionRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mdl, transport := newLiveModel(t, ctx)
	cases := append(actionProbeCases(), actionProbeCase{
		name: "silent_ordered_actions", user: "先向前进，再向左转，不要说话。",
		want: []string{probeForward, probeLeft}, silent: true,
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := &actionProbe{start: time.Now()}
			runner := newRoutingProbeRunner(t, ctx, mdl, probe)
			before := transport.count()
			err := runActionProbe(ctx, runner, probe, tc.user)
			calls := transport.count() - before
			checkActionProbe(t, probe, tc, calls, err)
			assertProbeRouting(t, probe, tc, calls)
		})
	}
}

func TestProbeBatchValidation(t *testing.T) {
	for _, args := range []string{
		`{}`, `{"actions":[]}`, `{"actions":["forward","jump"]}`,
		`{"actions":["forward"],"unexpected":true}`, `{"actions":["forward"]}{}`,
		`{"actions":["forward","forward","forward","forward","forward"]}`,
	} {
		if got, err := decodeProbeBatch(args); err == nil || got != nil {
			t.Fatalf("invalid args %s accepted: %v, %v", args, got, err)
		}
	}
	got, err := decodeProbeBatch(`{"actions":["forward","turn_left"]}`)
	if err != nil || !slices.Equal(got, []string{probeForward, probeLeft}) {
		t.Fatalf("batch=%v err=%v", got, err)
	}
}
