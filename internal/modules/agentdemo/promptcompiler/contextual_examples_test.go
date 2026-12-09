package promptcompiler

import (
	"reflect"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func contextualTurnFixture() CompileInput {
	in := structuredTurnFixture()
	p := in.Character.Profile
	p.ExampleSelection = domain.ExampleSelectionContextual
	makeExample := func(id string, priority int, keywords ...string) domain.DialogueExample {
		e := exampleFixture(id, priority, id+"-answer")
		e.Keywords = keywords
		return e
	}
	disabled := makeExample("disabled", 100, "比赛", "WIN")
	disabled.Enabled = false
	p.Examples = []domain.DialogueExample{
		makeExample("aa", 10, "比赛"),
		makeExample("bb", 10, "比赛"),
		makeExample("cc", 10, "比赛"),
		makeExample("rank", 1, "比赛", "win"),
		makeExample("other", 100, "睡觉"),
		disabled,
	}
	in.CurrentMessage = "比赛 WIN current-only"
	return in
}

func TestContextualExamplesRuntimeAndPreview(t *testing.T) {
	in := contextualTurnFixture()
	out, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := CompileCharacterForMessage(in.Character, domain.MaxCharacterExampleRunes, in.CurrentMessage)
	if err != nil || !reflect.DeepEqual(out.Examples, preview.Examples) {
		t.Fatalf("preview mismatch: %+v %v", preview.Examples, err)
	}
	selected := []string{}
	reasons := map[string]string{}
	for _, decision := range out.Examples {
		reasons[decision.ID] = decision.Reason
		if decision.Selected {
			selected = append(selected, decision.ID)
		}
	}
	if !reflect.DeepEqual(selected, []string{"rank", "aa", "bb"}) || reasons["cc"] != "limit" || reasons["other"] != "no_match" || reasons["disabled"] != "disabled" {
		t.Fatalf("unexpected decisions: %+v", out.Examples)
	}
	if strings.Contains(out.Instruction, "current-only") || strings.Contains(out.Instruction, "other-answer") || strings.Contains(out.Instruction, `"keywords"`) {
		t.Fatal("unrelated text injected")
	}
	assertDiagnosticTotal(t, out)
}

func TestContextualExamplesIgnoreHistoryAndRespectBudget(t *testing.T) {
	in := contextualTurnFixture()
	in.CurrentMessage = "你好"
	in.History = []Message{{Role: "user", Content: "比赛 WIN"}, {Role: "assistant", Content: "历史"}}
	out, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, decision := range out.Examples {
		if decision.Selected {
			t.Fatalf("history triggered example: %+v", decision)
		}
	}
	preview, err := CompileCharacterForMessage(in.Character, 1, "比赛 WIN")
	if err != nil || preview.Examples[0].Reason != "budget" || preview.Examples[0].Selected {
		t.Fatalf("budget not respected: %+v %v", preview.Examples, err)
	}
}
