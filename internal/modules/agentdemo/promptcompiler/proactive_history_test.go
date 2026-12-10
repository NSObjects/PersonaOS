package promptcompiler

import (
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestHistoryBudgetRetainsDeliveredAssistantFollowUpWithUserExchange(t *testing.T) {
	history := []Message{
		{Role: string(schema.User), Content: "旧问题"},
		{Role: string(schema.Assistant), Content: "旧回答"},
		{Role: string(schema.User), Content: "新问题"},
		{Role: string(schema.Assistant), Content: "新回答"},
		{Role: string(schema.Assistant), Content: "主动跟进"},
	}
	got, remaining := selectHistory(history, 10)
	if !reflect.DeepEqual(got, history[2:]) || remaining != 0 {
		t.Fatalf("history=%+v remaining=%d", got, remaining)
	}
	got, _ = selectHistory(history, 9)
	if len(got) != 0 {
		t.Fatal("partial exchange retained")
	}
}
