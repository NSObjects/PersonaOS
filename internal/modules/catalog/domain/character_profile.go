package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrInvalidCharacterProfile indicates an unsupported or invalid role definition.
var ErrInvalidCharacterProfile = errors.New("invalid character profile")

const (
	// CharacterProfileSchemaVersion identifies the supported storage contract.
	CharacterProfileSchemaVersion = 1
	// MaxCharacterProfileBytes bounds serialized profiles, independently of prompt budgets.
	MaxCharacterProfileBytes = 64 * 1024
	// MaxCharacterIdentityRunes bounds the combined always-on profile text.
	MaxCharacterIdentityRunes = 3000
	// MaxCharacterScenarioRunes bounds default interaction context.
	MaxCharacterScenarioRunes = 500
	// MaxCharacterExampleRunes bounds a complete example's text.
	MaxCharacterExampleRunes = 1500

	// ExampleSelectionContextual opts in to literal keyword selection.
	ExampleSelectionContextual = "contextual"
	// MaxExampleKeywords bounds routing metadata per example.
	MaxExampleKeywords = 8
	// MaxExampleKeywordRunes bounds the length of each routing keyword.
	MaxExampleKeywordRunes = 32

	maxCharacterGreetings = 8
	maxCharacterExamples  = 32
	maxExampleMessages    = 12
	maxExamplePriority    = 100
	exampleRoleUser       = "user"
	exampleRoleAssistant  = "assistant"
)

// CharacterProfile is an operator-authored definition, not device authorization.
type CharacterProfile struct {
	SchemaVersion    int               `json:"schema_version"`
	Identity         string            `json:"identity"`
	Personality      string            `json:"personality,omitempty"`
	Behavior         string            `json:"behavior,omitempty"`
	SpeechStyle      string            `json:"speech_style,omitempty"`
	Scenario         string            `json:"scenario,omitempty"`
	Awareness        string            `json:"awareness,omitempty"`
	Instructions     string            `json:"instructions,omitempty"`
	Greetings        []string          `json:"greetings,omitempty"`
	Examples         []DialogueExample `json:"examples,omitempty"`
	ExampleSelection string            `json:"example_selection,omitempty"`
}

// DialogueExample is an illustrative exchange, never actual conversation history.
type DialogueExample struct {
	ID       string           `json:"id"`
	Scenario string           `json:"scenario,omitempty"`
	Messages []ExampleMessage `json:"messages"`
	Priority int              `json:"priority"`
	Enabled  bool             `json:"enabled"`
	Keywords []string         `json:"keywords,omitempty"`
}

// ExampleMessage contains only text and an illustrative speaker.
type ExampleMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ParseCharacterProfile decodes a bounded, versioned JSON definition.
func ParseCharacterProfile(raw string) (CharacterProfile, error) {
	type wireProfile CharacterProfile
	var profile wireProfile
	if len(raw) == 0 || len(raw) > MaxCharacterProfileBytes || !utf8.ValidString(raw) {
		return CharacterProfile{}, ErrInvalidCharacterProfile
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&profile); err != nil {
		return CharacterProfile{}, fmt.Errorf("%w: invalid JSON", ErrInvalidCharacterProfile)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return CharacterProfile{}, ErrInvalidCharacterProfile
	}
	value := CharacterProfile(profile)
	if err := value.Validate(); err != nil {
		return CharacterProfile{}, err
	}
	return value, nil
}

// UnmarshalJSON enforces the same definition contract inside published snapshots.
func (p *CharacterProfile) UnmarshalJSON(raw []byte) error {
	value, err := ParseCharacterProfile(string(raw))
	if err != nil {
		return err
	}
	*p = value
	return nil
}

// Validate checks storage bounds and complete examples without changing authored text.
func (p CharacterProfile) Validate() error {
	if p.SchemaVersion != CharacterProfileSchemaVersion || strings.TrimSpace(p.Identity) == "" {
		return fmt.Errorf("%w: identity or schema version", ErrInvalidCharacterProfile)
	}
	if err := validateProfileText(MaxCharacterIdentityRunes, p.Identity, p.Personality,
		p.Behavior, p.SpeechStyle, p.Awareness, p.Instructions); err != nil {
		return err
	}
	if err := validateProfileText(MaxCharacterScenarioRunes, p.Scenario); err != nil {
		return err
	}
	if len(p.Greetings) > maxCharacterGreetings || len(p.Examples) > maxCharacterExamples {
		return ErrInvalidCharacterProfile
	}
	for _, greeting := range p.Greetings {
		if strings.TrimSpace(greeting) == "" {
			return ErrInvalidCharacterProfile
		}
		if err := validateProfileText(MaxCharacterScenarioRunes, greeting); err != nil {
			return err
		}
	}
	if p.ExampleSelection != "" && p.ExampleSelection != "static" && p.ExampleSelection != ExampleSelectionContextual {
		return fmt.Errorf("%w: example selection", ErrInvalidCharacterProfile)
	}
	for _, example := range p.Examples {
		if p.ExampleSelection == ExampleSelectionContextual && example.Enabled && len(example.Keywords) == 0 {
			return fmt.Errorf("%w: contextual example requires keywords", ErrInvalidCharacterProfile)
		}
	}
	if err := validateDialogueExamples(p.Examples); err != nil {
		return err
	}
	encoded, err := json.Marshal(p)
	if err != nil || len(encoded) > MaxCharacterProfileBytes {
		return ErrInvalidCharacterProfile
	}
	return nil
}

func validateProfileText(limit int, fields ...string) error {
	count := 0
	for _, field := range fields {
		if len(field) > limit*utf8.UTFMax || !utf8.ValidString(field) {
			return ErrInvalidCharacterProfile
		}
		count += utf8.RuneCountInString(field)
		if count > limit {
			return fmt.Errorf("%w: text exceeds %d runes", ErrInvalidCharacterProfile, limit)
		}
	}
	return nil
}

func validateDialogueExamples(examples []DialogueExample) error {
	seen := make(map[string]bool, len(examples))
	for _, example := range examples {
		if !codePattern.MatchString(example.ID) || seen[example.ID] ||
			example.Priority < 0 || example.Priority > maxExamplePriority {
			return fmt.Errorf("%w: example ID or priority", ErrInvalidCharacterProfile)
		}
		seen[example.ID] = true
		if err := validateDialogueExample(example); err != nil {
			return err
		}
	}
	return nil
}

func validateDialogueExample(example DialogueExample) error {
	if len(example.Keywords) > MaxExampleKeywords {
		return fmt.Errorf("%w: too many example keywords", ErrInvalidCharacterProfile)
	}
	seen := make(map[string]bool, len(example.Keywords))
	for _, keyword := range example.Keywords {
		key := strings.ToLower(strings.TrimSpace(keyword))
		if key == "" || seen[key] {
			return fmt.Errorf("%w: blank or duplicate example keyword", ErrInvalidCharacterProfile)
		}
		if err := validateProfileText(MaxExampleKeywordRunes, keyword); err != nil {
			return err
		}
		seen[key] = true
	}
	if len(example.Messages) == 0 || len(example.Messages) > maxExampleMessages || len(example.Messages)%2 != 0 {
		return fmt.Errorf("%w: incomplete example", ErrInvalidCharacterProfile)
	}
	fields := make([]string, 0, len(example.Messages)+1)
	fields = append(fields, example.Scenario)
	for i, message := range example.Messages {
		want := exampleRoleUser
		if i%2 == 1 {
			want = exampleRoleAssistant
		}
		if message.Role != want || strings.TrimSpace(message.Content) == "" {
			return fmt.Errorf("%w: invalid example message", ErrInvalidCharacterProfile)
		}
		fields = append(fields, message.Content)
	}
	return validateProfileText(MaxCharacterExampleRunes, fields...)
}

// Clone isolates every nested slice for future catalog and publication boundaries.
func (p CharacterProfile) Clone() CharacterProfile {
	p.Greetings = slices.Clone(p.Greetings)
	p.Examples = slices.Clone(p.Examples)
	for i := range p.Examples {
		p.Examples[i].Messages = slices.Clone(p.Examples[i].Messages)
		p.Examples[i].Keywords = slices.Clone(p.Examples[i].Keywords)
	}
	return p
}
