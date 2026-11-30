package usecase

import (
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func testAssistantMessage(text string, calls []schema.FunctionToolCall) *schema.AgenticMessage {
	msg := &schema.AgenticMessage{Role: schema.AgenticRoleTypeAssistant}
	if text != "" {
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&schema.AssistantGenText{Text: text}))
	}
	for _, call := range calls {
		msg.ContentBlocks = append(msg.ContentBlocks, schema.NewContentBlock(&call))
	}
	return msg
}

func testMessageText(msg *schema.AgenticMessage) string {
	if msg == nil {
		return ""
	}
	var text strings.Builder
	for _, block := range msg.ContentBlocks {
		if block == nil {
			continue
		}
		if block.UserInputText != nil {
			text.WriteString(block.UserInputText.Text)
		}
		if block.AssistantGenText != nil {
			text.WriteString(block.AssistantGenText.Text)
		}
		if result := block.FunctionToolResult; result != nil {
			for _, part := range result.Content {
				if part != nil && part.Text != nil {
					text.WriteString(part.Text.Text)
				}
			}
		}
	}
	return text.String()
}

func firstToolResult(msg *schema.AgenticMessage) *schema.FunctionToolResult {
	if msg == nil {
		return nil
	}
	for _, block := range msg.ContentBlocks {
		if block != nil && block.FunctionToolResult != nil {
			return block.FunctionToolResult
		}
	}
	return nil
}

func TestAssistantTextExcludesNonTextContent(t *testing.T) {
	msg := assistantAgenticMessage("正式回答")
	msg.ContentBlocks = append(msg.ContentBlocks,
		schema.NewContentBlock(&schema.Reasoning{Text: "内部推理"}),
		schema.NewContentBlock(&schema.FunctionToolCall{Name: "query", Arguments: policyEmptyArgs}),
	)
	if got := agenticAssistantText(msg); got != "正式回答" || !agenticHasToolCall(msg) {
		t.Fatalf("assistant text=%q", got)
	}
}
