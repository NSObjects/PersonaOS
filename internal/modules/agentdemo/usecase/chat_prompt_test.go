package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func TestStructuredPromptTraceExcludesContent(t *testing.T) {
	var events []ExecutionEvent
	ctx := WithExecutionObserver(t.Context(), func(event ExecutionEvent) {
		events = append(events, event)
	})
	active := domain.PublishedDeviceConfig{
		Version: 7,
		Character: domain.Character{
			Code:     "keeper",
			Name:     "守护者",
			Revision: 3,
			Profile: &domain.CharacterProfile{
				SchemaVersion: domain.CharacterProfileSchemaVersion,
				Identity:      "private-identity",
			},
		},
	}
	result, err := compileChatPrompt(ctx, ChatInput{Message: "private-user-input"}, active, "private-memory", false, promptBudget{InputRunes: structuredPromptInputRunes})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Phase != executionStart || events[1].Phase != executionEnd ||
		events[0].ID != events[1].ID || events[1].Error != "" {
		t.Fatalf("unexpected compiler trace: %+v", events)
	}
	var detail struct {
		Structured       bool  `json:"structured"`
		InputRunes       int   `json:"input_runes"`
		PublishedVersion int64 `json:"published_version"`
	}
	if err := json.Unmarshal([]byte(events[1].Output), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.Structured || detail.InputRunes != result.InputRunes || detail.PublishedVersion != active.Version {
		t.Fatalf("incorrect trace metadata: %+v", detail)
	}
	for _, marker := range []string{"private-identity", "private-user-input", "private-memory"} {
		if strings.Contains(events[0].Input, marker) || strings.Contains(events[1].Output, marker) {
			t.Fatal("compiler trace exposed prompt contents")
		}
	}
}

func TestCanceledPromptDoesNotCompile(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := compileChatPrompt(ctx, ChatInput{}, domain.PublishedDeviceConfig{}, "", false, promptBudget{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled compile: %v", err)
	}
}

func TestRuntimeContextSnapshotsDoNotCarryAcrossTurns(t *testing.T) {
	first := runtimeContextSnapshot(t.Context(), ChatInput{}, "first-only")
	second := runtimeContextSnapshot(t.Context(), ChatInput{}, "")
	if got := first.Structured(); len(got) != 1 || got[0].Text != "first-only" {
		t.Fatalf("first snapshot: %+v", got)
	}
	if len(second.Structured()) != 0 {
		t.Fatal("context carried into another turn")
	}
}
