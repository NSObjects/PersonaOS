package responses_test

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

var visionCallEvents = []string{
	`{"type":"response.output_item.added","sequence_number":0,"output_index":0,"item":{"type":"function_call","id":"fc_probe","call_id":"call_vision_probe","name":"get_current_view","arguments":"","status":"in_progress"}}`,
	`{"type":"response.function_call_arguments.delta","sequence_number":1,"output_index":0,"item_id":"fc_probe","delta":"{"}`,
	`{"type":"response.function_call_arguments.delta","sequence_number":2,"output_index":0,"item_id":"fc_probe","delta":"}"}`,
	`{"type":"response.function_call_arguments.done","sequence_number":3,"output_index":0,"item_id":"fc_probe","arguments":"{}"}`,
	`{"type":"response.output_item.done","sequence_number":4,"output_index":0,"item":{"type":"function_call","id":"fc_probe","call_id":"call_vision_probe","name":"get_current_view","arguments":"{}","status":"completed"}}`,
	`{"type":"response.completed","sequence_number":5,"response":` + visionFunctionResponse + `}`,
}

var visionReplyEvents = []string{
	`{"type":"response.output_item.added","sequence_number":0,"output_index":0,"item":{"type":"message","id":"msg_probe","role":"assistant","status":"in_progress","content":[]}}`,
	`{"type":"response.content_part.added","sequence_number":1,"output_index":0,"content_index":0,"item_id":"msg_probe","part":{"type":"output_text","text":"","annotations":[]}}`,
	`{"type":"response.output_text.delta","sequence_number":2,"output_index":0,"content_index":0,"item_id":"msg_probe","delta":"red "}`,
	`{"type":"response.output_text.delta","sequence_number":3,"output_index":0,"content_index":0,"item_id":"msg_probe","delta":"square"}`,
	`{"type":"response.output_text.done","sequence_number":4,"output_index":0,"content_index":0,"item_id":"msg_probe","text":"red square"}`,
	`{"type":"response.content_part.done","sequence_number":5,"output_index":0,"content_index":0,"item_id":"msg_probe","part":{"type":"output_text","text":"red square","annotations":[]}}`,
	`{"type":"response.output_item.done","sequence_number":6,"output_index":0,"item":{"type":"message","id":"msg_probe","role":"assistant","status":"completed","content":[{"type":"output_text","text":"red square","annotations":[]}]}}`,
	`{"type":"response.completed","sequence_number":7,"response":` + visionTextResponse + `}`,
}

func writeVisionEvents(t *testing.T, w http.ResponseWriter, events []string, err error) {
	t.Helper()
	if err != nil {
		t.Logf("stream fixture rejected request: %s", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "missing flusher", http.StatusInternalServerError)
		return
	}
	for _, event := range events {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
			return
		}
		flusher.Flush()
	}
}

func visionStreamHandler(t *testing.T, camera *visionProbeTool, calls *atomic.Int32) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := decodeVisionWireMode(r, true)
		switch calls.Add(1) {
		case 1:
			if err == nil {
				err = verifyVisionToolDefinition(body)
			}
			writeVisionEvents(t, w, visionCallEvents, err)
		case 2:
			if err == nil {
				err = verifyVisionOutput(body, camera.jpeg)
			}
			writeVisionEvents(t, w, visionReplyEvents, err)
		default:
			http.Error(w, "unexpected model invocation", http.StatusBadRequest)
		}
	}
}

func TestNativeVisionEnhancedToolStreamingContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	camera := &visionProbeTool{jpeg: visionJPEGFixture(t)}
	var calls atomic.Int32
	mdl := newVisionContractModel(t, ctx, visionStreamHandler(t, camera, &calls))
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name:          "vision_stream_contract",
		Description:   "Native streaming vision protocol probe",
		Instruction:   "Use the camera tool to answer the question.",
		Model:         mdl,
		MaxIterations: 4,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{camera},
		}},
	})
	if err != nil {
		t.Fatal("construct streaming vision agent")
	}
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent, EnableStreaming: true})
	iter := runner.Query(ctx, "What color is the square in the camera?")
	var reply string
	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			t.Fatalf("streaming vision agent failed: requests=%d tool_calls=%d error_type=%T", calls.Load(), camera.calls.Load(), event.Err)
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		msg, err := event.Output.MessageOutput.GetMessage()
		if err != nil {
			t.Fatal("read streaming vision output")
		}
		if value := visionContractText(msg); value != "" {
			reply = value
		}
	}
	if reply != visionReply || calls.Load() != 2 || camera.calls.Load() != 1 {
		t.Fatalf("streaming vision contract failed: requests=%d tool_calls=%d", calls.Load(), camera.calls.Load())
	}
}
