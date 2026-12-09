package memory

import (
	"strings"
	"testing"
)

func TestEntryMutationValidation(t *testing.T) {
	valid := EntryMutation{Kind: EntryPreference, Content: "喜欢阅读", Evidence: EntryEvidence{MessageID: 1, Quote: "喜欢阅读"}}
	if err := ValidateEntryMutations([]EntryMutation{valid, valid}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []EntryMutation{
		{Kind: EntryPreference, Content: "missing source"},
		{Kind: "invalid", Content: valid.Content, Evidence: valid.Evidence},
		{Kind: EntryGoal, Content: strings.Repeat("字", MaxEntryContentRunes+1), Evidence: valid.Evidence},
		{Kind: EntryGoal, Content: valid.Content, Evidence: EntryEvidence{MessageID: 1, Quote: " "}},
		{ID: 2, Kind: valid.Kind, Content: valid.Content, Evidence: valid.Evidence},
	} {
		if err := ValidateEntryMutations([]EntryMutation{item}); err == nil {
			t.Fatalf("invalid mutation accepted: %+v", item)
		}
	}
	valid.ID, valid.Revision = 2, 1
	if err := ValidateEntryMutations([]EntryMutation{valid, valid}); err == nil {
		t.Fatal("duplicate update accepted")
	}
}
