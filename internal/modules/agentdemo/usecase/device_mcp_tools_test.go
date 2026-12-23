package usecase

import (
	"context"
	"encoding/json"
	"testing"
)

func TestDeviceMCPToolUsesDiscoveredSchemaAndReturnsResult(t *testing.T) {
	var got json.RawMessage
	entry, err := NewDeviceMCPTool("device.move", "Move the device", json.RawMessage(`{"type":"object","properties":{"steps":{"type":"integer"}},"required":["steps"]}`), func(_ context.Context, args json.RawMessage) (string, error) {
		got = append(got[:0], args...)
		return `{"ok":true}`, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := entry.Info(t.Context())
	if err != nil || info.Name != "device.move" || info.Desc != "Move the device" || info.ParamsOneOf == nil {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	result, err := entry.InvokableRun(t.Context(), `{"steps":2}`)
	if err != nil || result != `{"ok":true}` || string(got) != `{"steps":2}` {
		t.Fatalf("result=%q args=%s err=%v", result, got, err)
	}
}
