package promptcompiler

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/contextregistry"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// ErrRequiredBudget indicates that mandatory input cannot fit the estimated budget.
var ErrRequiredBudget = errors.New("required prompt blocks exceed input budget")

// Message is a real conversation message, not a character example.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompileInput is a turn-local snapshot. The caller resolves actual permissions,
// recalls memory and prepares bounded observations before compilation.
type CompileInput struct {
	Character            domain.Character
	PublishedVersion     int64
	Spoken               bool
	ControlInstruction   string
	KnowledgeInstruction string
	Context              contextregistry.Snapshot
	History              []Message
	CurrentMessage       string
	IdleFollowUp         bool
	// InputBudgetRunes is a structured-mode estimate after the caller reserves
	// output, tools and loop headroom. Legacy mode deliberately ignores it.
	InputBudgetRunes int
}

// CompileResult contains the instruction and native Eino conversation messages.
// Diagnostics contain sizes and identifiers, not prompt text.
type CompileResult struct {
	Instruction       string
	Messages          []*schema.AgenticMessage
	Blocks            []BlockDiagnostic
	Examples          []ExampleDecision
	OmittedBlocks     []string
	HistoryOmitted    int
	InputRunes        int
	CharacterRevision int64
	PublishedVersion  int64
}

type instructionBlock struct {
	id   string
	text string
}

func (r *CompileResult) appendInstruction(block instructionBlock) {
	if block.text == "" {
		return
	}
	r.Instruction += block.text
	r.Blocks = append(r.Blocks, blockDiagnostic(block.id, block.text))
	r.InputRunes += utf8.RuneCountInString(block.text)
}

// Compile builds the first model request without IO or mutation of caller data.
// The caller supplies the already trimmed legacy history; structured mode
// additionally applies an explicit whole-input character budget.
func Compile(in CompileInput) (CompileResult, error) {
	if in.Character.Profile == nil {
		return compileLegacy(in), nil
	}
	return compileStructured(in)
}

func newResult(in CompileInput) CompileResult {
	return CompileResult{
		CharacterRevision: in.Character.Revision,
		PublishedVersion:  in.PublishedVersion,
	}
}

func compileLegacy(in CompileInput) CompileResult {
	out := newResult(in)
	for _, block := range []instructionBlock{
		{"platform", platformInstruction},
		{"legacy_character", renderLegacy(in.Character)},
		{"spoken", voiceInstruction(in.Spoken)},
		{"control", in.ControlInstruction},
	} {
		out.appendInstruction(block)
	}
	for _, entry := range in.Context.Legacy() {
		out.appendInstruction(instructionBlock{string(entry.Source), entry.Text})
	}
	out.appendInstruction(instructionBlock{"knowledge", in.KnowledgeInstruction})
	out.appendIdleInstruction(in.IdleFollowUp)
	out.appendMessages(in.History, currentInput(in), nil, in.IdleFollowUp)
	return out
}

func compileStructured(in CompileInput) (CompileResult, error) {
	if in.InputBudgetRunes <= 0 {
		return CompileResult{}, ErrInvalidBudget
	}
	core, err := CompileCharacter(in.Character, 0)
	if err != nil {
		return CompileResult{}, err
	}
	out := newResult(in)
	for _, block := range []instructionBlock{
		{"platform", platformInstruction},
		{"character_profile", core.Instruction},
		{"spoken", voiceInstruction(in.Spoken)},
		{"control", in.ControlInstruction},
		{"knowledge", in.KnowledgeInstruction},
	} {
		out.appendInstruction(block)
	}
	out.appendIdleInstruction(in.IdleFollowUp)
	current := currentInput(in)
	remaining := in.InputBudgetRunes - out.InputRunes - utf8.RuneCountInString(current)
	if remaining < 0 {
		return CompileResult{}, ErrRequiredBudget
	}
	contexts, remaining := out.selectContext(in.Context, remaining)
	history, remaining := selectHistory(in.History, remaining)
	out.HistoryOmitted = len(in.History) - len(history)
	if err := out.appendExamples(in.Character, remaining, strings.TrimSpace(in.CurrentMessage)); err != nil {
		return CompileResult{}, err
	}
	out.appendMessages(history, current, contexts, in.IdleFollowUp)
	return out, nil
}

func (r *CompileResult) appendExamples(character domain.Character, remaining int, current string) error {
	examples, decisions, err := selectExamples(*character.Profile, min(remaining, domain.MaxCharacterExampleRunes), current)
	if err != nil {
		return err
	}
	r.Examples = decisions
	r.appendInstruction(instructionBlock{"dialog_examples", examples})
	return nil
}

func (r *CompileResult) appendMessages(history []Message, current string, contexts []instructionBlock, idle bool) {
	r.Messages = make([]*schema.AgenticMessage, 0, len(history)+len(contexts)+1)
	historySize := BlockDiagnostic{ID: "history"}
	for _, item := range history {
		if item.Role == string(schema.User) {
			r.Messages = append(r.Messages, schema.UserAgenticMessage(item.Content))
		} else {
			r.Messages = append(r.Messages, &schema.AgenticMessage{
				Role: schema.AgenticRoleTypeAssistant,
				ContentBlocks: []*schema.ContentBlock{
					schema.NewContentBlock(&schema.AssistantGenText{Text: item.Content}),
				},
			})
		}
		historySize.Runes += utf8.RuneCountInString(item.Content)
		historySize.Bytes += len(item.Content)
	}
	if len(history) > 0 {
		r.Blocks = append(r.Blocks, historySize)
		r.InputRunes += historySize.Runes
	}
	for _, block := range contexts {
		r.Messages = append(r.Messages, schema.UserAgenticMessage(block.text))
		r.Blocks = append(r.Blocks, blockDiagnostic(block.id, block.text))
		r.InputRunes += utf8.RuneCountInString(block.text)
	}
	r.Messages = append(r.Messages, schema.UserAgenticMessage(current))
	id := "current_user"
	if idle {
		id = "idle_follow_up_event"
	}
	r.Blocks = append(r.Blocks, blockDiagnostic(id, current))
	r.InputRunes += utf8.RuneCountInString(current)
}
