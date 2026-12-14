package promptcompiler

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/contextregistry"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func TestCompileLegacyTurnPreservesOrder(t *testing.T) {
	in := CompileInput{
		Character:            characterFixture(),
		PublishedVersion:     9,
		Spoken:               true,
		ControlInstruction:   "[control]",
		Context:              contextregistry.NewSnapshot("[memory]", "[actions]", "[perception]"),
		KnowledgeInstruction: "[knowledge]",
		History:              []Message{{Role: string(schema.User), Content: "之前的问题"}, {Role: string(schema.Assistant), Content: "之前的回答"}},
		CurrentMessage:       " 现在的问题 ",
		InputBudgetRunes:     1,
	}
	out, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	want := platformInstruction + renderLegacy(in.Character) + spokenInstruction + "[control][memory][actions][perception][knowledge]"
	if out.Instruction != want || out.PublishedVersion != 9 || len(out.OmittedBlocks) != 0 {
		t.Fatal("legacy instruction or metadata changed")
	}
	if len(out.Messages) != 3 || out.Messages[1].Role != schema.AgenticRoleTypeAssistant ||
		!reflect.DeepEqual(out.Messages[0], schema.UserAgenticMessage(in.History[0].Content)) ||
		!reflect.DeepEqual(out.Messages[2], schema.UserAgenticMessage("现在的问题")) {
		t.Fatal("legacy message semantics changed")
	}
	assertDiagnosticTotal(t, out)
}

func structuredTurnFixture() CompileInput {
	in := CompileInput{
		Character:        characterFixture(),
		CurrentMessage:   "当前请求",
		InputBudgetRunes: 12000,
	}
	in.Character.Profile = profileFixture()
	return in
}

func TestStructuredTurnSeparatesContextAndExamples(t *testing.T) {
	in := structuredTurnFixture()
	in.Context = contextregistry.NewSnapshot("memory-marker", "action-marker", "perception-marker")
	in.ControlInstruction = "[control]"
	in.KnowledgeInstruction = "[knowledge]"
	in.Character.Profile.Examples = []domain.DialogueExample{exampleFixture("aa", 1, "example-marker")}
	out, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"memory-marker", "action-marker", "perception-marker", in.Character.Persona} {
		if strings.Contains(out.Instruction, marker) {
			t.Fatalf("unexpected system instruction content: %q", marker)
		}
	}
	if !strings.Contains(out.Instruction, "example-marker") || len(out.Messages) != 4 {
		t.Fatal("examples or context were misplaced")
	}
	for _, message := range out.Messages {
		if message.Role != schema.AgenticRoleTypeUser {
			t.Fatal("runtime data must not be a system or assistant message")
		}
	}
	if !reflect.DeepEqual(out.Messages[3], schema.UserAgenticMessage(in.CurrentMessage)) {
		t.Fatal("current user message was changed")
	}
	assertDiagnosticTotal(t, out)
}

func TestStructuredTurnBudgetKeepsCompleteHistory(t *testing.T) {
	in := structuredTurnFixture()
	base, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	in.History = []Message{
		{Role: string(schema.User), Content: "旧问题"},
		{Role: string(schema.Assistant), Content: "旧回答"},
		{Role: string(schema.User), Content: "新问题"},
		{Role: string(schema.Assistant), Content: "新回答"},
	}
	in.Context = contextregistry.NewSnapshot(strings.Repeat("甲", 100), "", "")
	in.InputBudgetRunes = base.InputRunes + 6
	got, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	if got.InputRunes != in.InputBudgetRunes || got.HistoryOmitted != 2 ||
		!reflect.DeepEqual(got.OmittedBlocks, []string{"memory"}) {
		t.Fatalf("unexpected budget diagnostics: %+v", got)
	}
	if len(got.Messages) != 3 || !reflect.DeepEqual(got.Messages[0], schema.UserAgenticMessage("新问题")) ||
		got.Messages[1].Role != schema.AgenticRoleTypeAssistant {
		t.Fatal("history must contain the newest complete exchange")
	}
	assertDiagnosticTotal(t, got)
	in.InputBudgetRunes = base.InputRunes - 1
	if _, err := Compile(in); !errors.Is(err, ErrRequiredBudget) {
		t.Fatalf("required input silently truncated: %v", err)
	}
}

func assertDiagnosticTotal(t *testing.T, out CompileResult) {
	t.Helper()
	total := 0
	for _, block := range out.Blocks {
		total += block.Runes
	}
	if total != out.InputRunes || total < utf8.RuneCountInString(out.Instruction) {
		t.Fatalf("incorrect diagnostic total: %d != %d", total, out.InputRunes)
	}
}

func TestVisionFollowsRuntimeCapability(t *testing.T) {
	for _, in := range []CompileInput{structuredTurnFixture(), {Character: characterFixture(), CurrentMessage: "镜头里有什么？"}} {
		for _, enabled := range []bool{true, false} {
			in.Vision = enabled
			out, err := Compile(in)
			if err != nil || strings.Contains(out.Instruction, "get_current_view") != enabled {
				t.Fatalf("vision instruction mismatch, want enabled=%t err=%v", enabled, err)
			}
			assertDiagnosticTotal(t, out)
		}
	}
}
