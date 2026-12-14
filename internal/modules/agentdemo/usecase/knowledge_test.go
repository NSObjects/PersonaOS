package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	knowledgeFixtureKey      = "lore-v1"
	knowledgeFixtureFact     = "月光徽章的颜色是琥珀金。"
	knowledgeFixtureQuestion = "月光徽章是什么颜色？"
	knowledgeFixturePersona  = "依据事实回答"
	knowledgeFixtureArgs     = `{"query":"月光徽章","mention":"月光徽章"}`
	knowledgeFixtureFallback = "这次我暂时查不到资料。"
)

type knowledgeRetrieverStub struct {
	versions []string
	query    string
}

func (s *knowledgeRetrieverStub) Retrieve(_ context.Context, versions []string, query string) ([]*schema.Document, error) {
	s.versions = slices.Clone(versions)
	s.query = query
	return []*schema.Document{{ID: knowledgeFixtureKey, Content: knowledgeFixtureFact}}, nil
}

func TestKnowledgeRetrieverScopesPublishedCorpora(t *testing.T) {
	stub := &knowledgeRetrieverStub{}
	active := []domain.Resource{
		{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: knowledgeFixtureKey, Enabled: true},
		{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: "private", Enabled: false},
		{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: knowledgeFixtureKey, Enabled: true},
	}
	entry, err := newKnowledgeTool(stub, active)
	if err != nil {
		t.Fatal(err)
	}
	search, ok := entry.(*knowledgeSearchTool)
	if !ok {
		t.Fatal("knowledge search tool missing")
	}
	got, err := search.InvokableRun(context.Background(), `{"query":"月光徽章","mention":"月光徽章","versions":["private"]}`)
	if err != nil || !strings.Contains(got, knowledgeFixtureFact) {
		t.Fatalf("result=%q err=%v", got, err)
	}
	if !slices.Equal(stub.versions, []string{knowledgeFixtureKey}) || stub.query != "月光徽章" {
		t.Fatalf("unexpected retrieval scope=%v query=%q", stub.versions, stub.query)
	}
}

func TestKnowledgeSearchFiltersNamedObjects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    string
		wantHit bool
	}{
		{"named object exists", `{"query":"月光徽章是什么颜色","mention":"月光徽章"}`, true},
		{"equivalent name matches", `{"query":"月光胸牌是什么颜色","mention":"月光胸牌| 月光徽章"}`, true},
		{"similar object is excluded", `{"query":"月光钥匙是什么颜色","mention":"月光钥匙"}`, false},
		{"semantic query without a name", `{"query":"什么东西是琥珀金色","mention":""}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			search := knowledgeSearchTool{retriever: &knowledgeRetrieverStub{}, versions: []string{knowledgeFixtureKey}}
			got, err := search.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantHit && !strings.Contains(got, knowledgeFixtureFact) || !tc.wantHit && got != knowledgeNotFound {
				t.Fatalf("got %q, want hit=%t", got, tc.wantHit)
			}
		})
	}
}

func TestKnowledgeRejectsPathAndMissingConfiguration(t *testing.T) {
	active := []domain.Resource{{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: "../private", Enabled: true}}
	if _, err := newKnowledgeTool(&knowledgeRetrieverStub{}, active); err == nil {
		t.Fatal("path traversal accepted")
	}
	active[0].Reference = knowledgeFixtureKey
	if _, err := newKnowledgeTool(nil, active); err == nil {
		t.Fatal("missing Redis knowledge configuration accepted")
	}
	active[0].Enabled = false
	if entry, err := newKnowledgeTool(nil, active); err != nil || entry != nil {
		t.Fatalf("disabled knowledge tool=%v err=%v", entry, err)
	}
}

type knowledgeCallingModel struct {
	sawInstruction bool
	grounded       bool
	unavailable    bool
	sawUnavailable bool
}

func (m *knowledgeCallingModel) Generate(_ context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.AgenticMessage, error) {
	m.sawInstruction = strings.Contains(testMessageText(messages[0]), knowledgeInstruction)
	last := messages[len(messages)-1]
	if firstToolResult(last) != nil {
		if m.unavailable {
			m.sawUnavailable = testMessageText(last) == knowledgeUnavailable
			return testAssistantMessage(knowledgeFixtureFallback, nil), nil
		}
		m.grounded = strings.Contains(testMessageText(last), knowledgeFixtureFact)
		return testAssistantMessage(knowledgeFixtureFact, nil), nil
	}
	for _, info := range model.GetCommonOptions(nil, opts...).Tools {
		if info.Name == knowledgeToolName {
			return testAssistantMessage("", []schema.FunctionToolCall{{
				CallID: "knowledge-call", Name: knowledgeToolName, Arguments: knowledgeFixtureArgs,
			}}), nil
		}
	}
	return testAssistantMessage("没有知识库。", nil), nil
}

func (m *knowledgeCallingModel) Stream(ctx context.Context, messages []*schema.AgenticMessage, opts ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{msg}), nil
}

func TestAgentRetrievesKnowledgeInTextAndVoice(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		active := domain.PublishedDeviceConfig{
			Character:      domain.Character{Name: testCharacterName, Persona: knowledgeFixturePersona},
			KnowledgeBases: []domain.Resource{{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: knowledgeFixtureKey, Enabled: true}},
		}
		m := &knowledgeCallingModel{}
		u := NewChatUsecase(&fakeConfigReader{value: active}, m).WithKnowledgeRetriever(&knowledgeRetrieverStub{})
		var spoken strings.Builder
		var emit func(string) error
		if streaming {
			emit = func(delta string) error {
				spoken.WriteString(delta)
				return nil
			}
		}
		var records []ExecutionEvent
		ctx := WithExecutionObserver(context.Background(), func(event ExecutionEvent) { records = append(records, event) })
		reply, _, err := u.runChat(ctx, ChatInput{DeviceTypeID: 7, Message: knowledgeFixtureQuestion}, active, emit)
		if err != nil || !m.sawInstruction || !m.grounded || reply != knowledgeFixtureFact {
			t.Fatalf("stream=%t instruction=%t grounded=%t reply=%q err=%v", streaming, m.sawInstruction, m.grounded, reply, err)
		}
		var retrieved bool
		for _, record := range records {
			if record.Kind == "rag" && record.Phase == executionEnd && record.Output == "1 candidates, 1 returned" {
				retrieved = true
			}
		}
		if !retrieved {
			t.Fatalf("missing retrieval event: %+v", records)
		}
		if streaming && spoken.String() != reply {
			t.Fatalf("spoken=%q reply=%q", spoken.String(), reply)
		}
	}
}

func TestAgentOmitsKnowledgeInstructionWithoutBoundCorpus(t *testing.T) {
	active := domain.PublishedDeviceConfig{
		Character: domain.Character{Name: testCharacterName, Persona: knowledgeFixturePersona},
	}
	m := &knowledgeCallingModel{}
	u := NewChatUsecase(&fakeConfigReader{value: active}, m).WithKnowledgeRetriever(&knowledgeRetrieverStub{})
	_, err := u.Chat(t.Context(), ChatInput{DeviceTypeID: 7, Message: knowledgeFixtureQuestion})
	if err != nil {
		t.Fatal(err)
	}
	if m.sawInstruction {
		t.Fatal("knowledge instruction present without a bound corpus")
	}
}

type unavailableKnowledgeRetriever struct {
	deadline bool
	calls    int
}

func (s *unavailableKnowledgeRetriever) Retrieve(ctx context.Context, _ []string, _ string) ([]*schema.Document, error) {
	s.calls++
	deadline, ok := ctx.Deadline()
	s.deadline = ok && time.Until(deadline) <= knowledgeReadTimeout
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("fixture backend unavailable")
}

func TestKnowledgeFailureReturnsFeedbackButPreservesCancellation(t *testing.T) {
	stub := &unavailableKnowledgeRetriever{}
	search := knowledgeSearchTool{retriever: stub, versions: []string{knowledgeFixtureKey}}
	got, err := search.InvokableRun(context.Background(), knowledgeFixtureArgs)
	if err != nil || got != knowledgeUnavailable || !stub.deadline {
		t.Fatalf("knowledge feedback=%q deadline=%t err=%v", got, stub.deadline, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := search.InvokableRun(ctx, knowledgeFixtureArgs); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled retrieval returned %v", err)
	}
}

func TestAgentRecoversFromKnowledgeOutage(t *testing.T) {
	active := domain.PublishedDeviceConfig{
		Character:      domain.Character{Name: testCharacterName, Persona: knowledgeFixturePersona},
		KnowledgeBases: []domain.Resource{{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: knowledgeFixtureKey, Enabled: true}},
	}
	for _, streaming := range []bool{false, true} {
		m := &knowledgeCallingModel{unavailable: true}
		u := NewChatUsecase(&fakeConfigReader{value: active}, m).WithKnowledgeRetriever(&unavailableKnowledgeRetriever{})
		var spoken strings.Builder
		var emit func(string) error
		if streaming {
			emit = func(delta string) error {
				spoken.WriteString(delta)
				return nil
			}
		}
		reply, _, err := u.runChat(context.Background(), ChatInput{DeviceTypeID: 7, Message: knowledgeFixtureQuestion}, active, emit)
		if err != nil || !m.sawUnavailable || reply != knowledgeFixtureFallback {
			t.Fatalf("stream=%t feedback=%t reply=%q err=%v", streaming, m.sawUnavailable, reply, err)
		}
		if streaming && spoken.String() != reply {
			t.Fatalf("spoken=%q reply=%q", spoken.String(), reply)
		}
	}
}

func TestKnowledgeFailureSuppressesSubsequentRetrievalOnlyWithinTurn(t *testing.T) {
	stub := &unavailableKnowledgeRetriever{}
	resources := []domain.Resource{{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: knowledgeFixtureKey, Enabled: true}}
	entry, err := newKnowledgeTool(stub, resources)
	if err != nil {
		t.Fatal(err)
	}
	search, ok := entry.(*knowledgeSearchTool)
	if !ok {
		t.Fatal("expected scoped knowledge tool")
	}
	for _, args := range []string{knowledgeFixtureArgs, `{"query":"另一个角色事实","mention":""}`} {
		got, err := search.InvokableRun(t.Context(), args)
		if err != nil || got != knowledgeUnavailable {
			t.Fatalf("feedback=%q err=%v", got, err)
		}
	}
	if stub.calls != 1 {
		t.Fatalf("failed retrieval repeated %d times", stub.calls)
	}
	fresh, err := newKnowledgeTool(stub, resources)
	if err != nil {
		t.Fatal(err)
	}
	freshSearch, ok := fresh.(*knowledgeSearchTool)
	if !ok {
		t.Fatal("expected fresh knowledge tool")
	}
	if got, err := freshSearch.InvokableRun(t.Context(), knowledgeFixtureArgs); err != nil || got != knowledgeUnavailable || stub.calls != 2 {
		t.Fatalf("new turn did not attempt retrieval: calls=%d result=%q err=%v", stub.calls, got, err)
	}
}

func TestKnowledgeSuccessfulQueriesDoNotTripFailureGuard(t *testing.T) {
	stub := &knowledgeRetrieverStub{}
	search := &knowledgeSearchTool{retriever: stub, versions: []string{knowledgeFixtureKey}}
	const nextArgs = `{"query":"第二个问题","mention":""}`
	for _, args := range []string{knowledgeFixtureArgs, nextArgs} {
		if got, err := search.InvokableRun(t.Context(), args); err != nil || !strings.Contains(got, knowledgeFixtureFact) {
			t.Fatalf("successful retrieval=%q err=%v", got, err)
		}
	}
	if stub.query != "第二个问题" || search.failed.Load() {
		t.Fatal("valid follow-up lookup was suppressed")
	}
}
