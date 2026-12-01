package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/NSObjects/go-speech/speecherr"
	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	schemaopenai "github.com/cloudwego/eino/schema/openai"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func TestExecutionCallbacksPairInvocations(t *testing.T) {
	var events []ExecutionEvent
	ctx := WithExecutionObserver(context.Background(), func(event ExecutionEvent) { events = append(events, event) })
	h := &executionCallbacks{observer: observerFrom(ctx)}
	info := &callbacks.RunInfo{Name: "query", Component: components.ComponentOfTool}
	first := h.OnStart(ctx, info, "first input")
	second := h.OnStart(ctx, info, "second input")
	h.OnEnd(second, info, "second result")
	h.OnError(first, info, errors.New("secret provider detail"))
	if len(events) != 4 || events[0].ID == events[1].ID || events[1].ID != events[2].ID || events[0].ID != events[3].ID {
		t.Fatalf("events=%+v, want paired concurrent invocations", events)
	}
	if events[2].Output != "second result" || events[3].Error != "execution failed" {
		t.Fatalf("events=%+v, want result and sanitized error", events)
	}
}

func TestExecutionCallbacksStream(t *testing.T) {
	var events []ExecutionEvent
	ctx := WithExecutionObserver(context.Background(), func(event ExecutionEvent) { events = append(events, event) })
	h := &executionCallbacks{observer: observerFrom(ctx)}
	info := &callbacks.RunInfo{Type: "fake", Component: components.ComponentOfAgenticModel}
	ObserveConfiguredModelOptions(ctx, map[string]any{
		"reasoning": map[string]any{"effort": "none"}, "private_key": "secret",
	})
	run := h.OnStart(ctx, info, &model.AgenticCallbackInput{
		Messages: []*schema.AgenticMessage{schema.UserAgenticMessage("stream input")},
		Tools:    []*schema.ToolInfo{{Name: "get_weather", Desc: "Get city weather"}},
	})
	output := schema.StreamReaderFromArray([]callbacks.CallbackOutput{
		&model.AgenticCallbackOutput{Message: testAssistantMessage("stream", nil)},
		&model.AgenticCallbackOutput{
			Message: &schema.AgenticMessage{
				Role:          schema.AgenticRoleTypeAssistant,
				ContentBlocks: []*schema.ContentBlock{schema.NewContentBlock(&schema.AssistantGenText{Text: " world"})},
				ResponseMeta:  &schema.AgenticResponseMeta{OpenAIExtension: &schemaopenai.ResponseMetaExtension{Status: schemaopenai.ResponseStatusCompleted}},
			},
			TokenUsage: &model.TokenUsage{TotalTokens: 5, CompletionTokensDetails: model.CompletionTokensDetails{ReasoningTokens: 2}},
		},
		&model.AgenticCallbackOutput{Message: &schema.AgenticMessage{ResponseMeta: &schema.AgenticResponseMeta{}}},
	})
	h.OnEndWithStreamOutput(run, info, output)
	h.streams.Wait()
	if len(events) != 3 || events[1].Phase != executionFirst || events[1].ID != events[0].ID || events[2].Output != "stream world" || events[2].Usage == nil || events[2].Usage.TotalTokens != 5 {
		t.Fatalf("events=%+v, want complete streamed response and usage", events)
	}
	for _, expected := range []string{"1 messages, 1 tools", "get_weather", "Get city weather", "Configured reasoning.effort: none"} {
		if !strings.Contains(events[0].Input, expected) {
			t.Fatalf("missing %q in %q", expected, events[0].Input)
		}
	}
	if strings.Contains(events[0].Input, "secret") || events[2].FinishReason != "stop" || events[2].Usage.CompletionTokensDetails.ReasoningTokens != 2 {
		t.Fatalf("incorrect model diagnostics: %+v", events)
	}
}

func TestChatPublishesNativeModelCallbacks(t *testing.T) {
	var mu sync.Mutex
	var events []ExecutionEvent
	ctx := WithExecutionObserver(context.Background(), func(event ExecutionEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{Name: streamTestCharacter, Persona: streamTestPersona},
	}}
	_, err := NewChatUsecase(config, &fakeChatModel{}).Chat(ctx, ChatInput{DeviceTypeID: 1, Message: streamTestMessage})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	var started, ended bool
	for _, event := range events {
		if event.Kind == executionModel {
			started = started || event.Phase == executionStart
			ended = ended || event.Phase == executionEnd
		}
	}
	if !started || !ended {
		t.Fatalf("events=%+v, want native model start and end", events)
	}
}

func TestExecutionFailurePreservesSpeechAndToolDiagnostics(t *testing.T) {
	var events []ExecutionEvent
	ctx := WithExecutionObserver(context.Background(), func(event ExecutionEvent) { events = append(events, event) })
	stage := startExecutionStage(ctx, "audio", "TTS", "")
	stage.finish("", fmt.Errorf("wrapped: %w", &speecherr.Error{
		Code: speecherr.CodeUnauthorized, Provider: expressiveTestProvider, Operation: "connect",
		RemoteCode: "45000000", Err: errors.New("private provider body"),
	}))
	failure := events[1].Failure
	if failure == nil || failure.Code != "unauthorized" || failure.RemoteCode != "45000000" ||
		failure.RequestID == "" || strings.Contains(failure.Message, "private") {
		t.Fatalf("failure=%+v", failure)
	}
	stage = startExecutionStage(ctx, executionTool, "query", "")
	stage.finish(networkFailure, nil)
	if events[3].Failure == nil || events[3].Failure.Code != failureCodeUnavailable || events[3].Output != networkFailure {
		t.Fatalf("tool failure=%+v", events[3])
	}
}
