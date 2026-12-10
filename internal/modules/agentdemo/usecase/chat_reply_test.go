package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

func TestReadAgentReplySuppressesKnownToolText(t *testing.T) {
	call := schema.FunctionToolCall{
		CallID: "weather-call", Name: weatherToolName, Arguments: httpFixtureCityArgs,
	}
	message := testAssistantMessage("我查查。", []schema.FunctionToolCall{call})
	for _, streaming := range []bool{false, true} {
		output := &adk.TypedMessageVariant[*schema.AgenticMessage]{AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: streaming, Message: message}
		if streaming {
			output.Message = nil
			output.MessageStream = schema.StreamReaderFromArray([]*schema.AgenticMessage{
				message, testAssistantMessage("等一下。", nil),
			})
		}
		reply, err := readAgentReply(t.Context(), output, func(delta string) error {
			t.Errorf("tool-call text reached output: %q", delta)
			return nil
		})
		if err != nil || reply != "" {
			t.Fatalf("streaming=%t reply=%q err=%v", streaming, reply, err)
		}
	}
}

func TestReadAgentStreamPreservesAlreadyEmittedText(t *testing.T) {
	call := schema.FunctionToolCall{
		CallID: "late-call", Name: weatherToolName, Arguments: `{"city":"北京"}`,
	}
	output := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: true,
		MessageStream: schema.StreamReaderFromArray([]*schema.AgenticMessage{
			testAssistantMessage("先看看。", nil),
			testAssistantMessage("", []schema.FunctionToolCall{call}),
			testAssistantMessage("不应继续朗读。", nil),
		}),
	}
	var emitted strings.Builder
	reply, err := readAgentReply(t.Context(), output, func(delta string) error {
		emitted.WriteString(delta)
		return nil
	})
	if err != nil || reply != "先看看。" || reply != emitted.String() {
		t.Fatalf("reply=%q emitted=%q err=%v", reply, emitted.String(), err)
	}
}

func TestReadAgentStreamEmitsNormalChunksSeparately(t *testing.T) {
	output := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: true,
		MessageStream: schema.StreamReaderFromArray([]*schema.AgenticMessage{
			testAssistantMessage(streamTestMessage, nil),
			testAssistantMessage("呀！", nil),
		}),
	}
	var chunks []string
	reply, err := readAgentReply(t.Context(), output, func(delta string) error {
		chunks = append(chunks, delta)
		return nil
	})
	if err != nil || reply != streamTestMessage+"呀！" || len(chunks) != 2 || chunks[0] != streamTestMessage || chunks[1] != "呀！" {
		t.Fatalf("reply=%q chunks=%q err=%v", reply, chunks, err)
	}
}

func TestReadAgentReplyDiscardsCanceledProviderOutput(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		msg := testAssistantMessage(streamTestFirstReply, nil)
		out := &adk.TypedMessageVariant[*schema.AgenticMessage]{
			AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: streaming, Message: msg,
		}
		if streaming {
			out.Message = nil
			out.MessageStream = schema.StreamReaderFromArray([]*schema.AgenticMessage{msg})
		}
		reply, err := readAgentReply(ctx, out, func(string) error {
			t.Error("canceled provider output was emitted")
			return nil
		})
		if !errors.Is(err, context.Canceled) || reply != "" {
			t.Fatalf("streaming=%t reply=%q err=%v", streaming, reply, err)
		}
	}
}

func TestReadAgentStreamStopsAfterConsumerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: true,
		MessageStream: schema.StreamReaderFromArray([]*schema.AgenticMessage{
			testAssistantMessage(streamTestFirstReply, nil),
			testAssistantMessage(streamTestFullReply, nil),
		}),
	}
	calls := 0
	reply, err := readAgentReply(ctx, out, func(string) error {
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || reply != "" || calls != 1 {
		t.Fatalf("reply=%q calls=%d err=%v", reply, calls, err)
	}
}
