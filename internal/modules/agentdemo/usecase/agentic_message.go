package usecase

import (
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
	schemaopenai "github.com/cloudwego/eino/schema/openai"
)

func assistantAgenticMessage(text string) *schema.AgenticMessage {
	return &schema.AgenticMessage{
		Role: schema.AgenticRoleTypeAssistant,
		ContentBlocks: []*schema.ContentBlock{
			schema.NewContentBlock(&schema.AssistantGenText{Text: text}),
		},
	}
}

func agenticAssistantText(msg *schema.AgenticMessage) string {
	if msg == nil || msg.Role != schema.AgenticRoleTypeAssistant {
		return ""
	}
	var text strings.Builder
	for _, block := range msg.ContentBlocks {
		if block != nil && block.Type == schema.ContentBlockTypeAssistantGenText && block.AssistantGenText != nil {
			text.WriteString(block.AssistantGenText.Text)
		}
	}
	return text.String()
}

func agenticHasToolCall(msg *schema.AgenticMessage) bool {
	if msg == nil {
		return false
	}
	for _, block := range msg.ContentBlocks {
		if block != nil && block.FunctionToolCall != nil {
			return true
		}
	}
	return false
}

func agenticResponseStatus(msg *schema.AgenticMessage) string {
	if msg == nil || msg.ResponseMeta == nil || msg.ResponseMeta.OpenAIExtension == nil {
		return ""
	}
	return string(msg.ResponseMeta.OpenAIExtension.Status)
}

func checkAgenticStatus(msg *schema.AgenticMessage) error {
	switch status := agenticResponseStatus(msg); status {
	case string(schemaopenai.ResponseStatusFailed), string(schemaopenai.ResponseStatusIncomplete), string(schemaopenai.ResponseStatusCancelled):
		return fmt.Errorf("model response ended with status %s", status)
	default:
		return nil
	}
}
