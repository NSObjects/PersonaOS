package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

const (
	maxDemoMessageLength = 2000
	demoModelTimeout     = 45 * time.Second
)

// ConfigReader returns only an explicitly confirmed Device Type snapshot.
type ConfigReader interface {
	Get(context.Context, int64) (domain.PublishedDeviceConfig, error)
}

// Message is one user or assistant turn supplied by the browser.
type Message = promptcompiler.Message

// ChatInput references any Device Type configured in the admin interface.
type ChatInput struct {
	DeviceTypeID int64              `json:"device_type_id"`
	Message      string             `json:"message"`
	History      []Message          `json:"history"`
	SessionID    string             `json:"session_id"`
	Remember     bool               `json:"remember"`
	Perception   []SpeechPerception `json:"perception,omitempty"`

	memoryLease      *memoryTurnLease
	memoryDelivery   *memoryTurnDelivery
	characterBinding *conversationCharacterBinding
	origin           TurnOrigin
	spoken           bool
	expressive       bool
	controlReply     *controlReplyOutput
	deviceControls   *deviceControlTurn
	currentView      *viewTool
}

// ChatOutput is one real LLM reply, not a prerecorded or simulated answer.
type ChatOutput struct {
	DeviceTypeID   int64  `json:"device_type_id"`
	CharacterName  string `json:"character_name"`
	Reply          string `json:"reply"`
	MemoryQueued   bool   `json:"memory_queued"`
	DeviceControls int    `json:"device_controls,omitempty"`
}

// ChatUsecase uses Eino ADK, not an application-specific orchestration framework.
// Executable tools are resolved from the confirmed device configuration.
type ChatUsecase struct {
	configs        ConfigReader
	model          model.AgenticModel
	visionProvider VisionProvider
	modelOptions   map[string]any
	memory         *MemoryService
	knowledge      KnowledgeRetriever
	toolRegistry   *ToolRegistry
	runtime        ChatRuntimeResolver
}

// NewChatUsecase accepts a shared Eino model and active configuration reader.
func NewChatUsecase(configs ConfigReader, chatModel model.AgenticModel) *ChatUsecase {
	return &ChatUsecase{configs: configs, model: chatModel, toolRegistry: NewToolRegistry(nil)}
}

// WithMemory enables opt-in memory support without changing existing callers.
func (u *ChatUsecase) WithMemory(service *MemoryService) *ChatUsecase {
	u.memory = service
	return u
}

// WithToolRegistry installs the immutable, server-owned tool registry.
func (u *ChatUsecase) WithToolRegistry(registry *ToolRegistry) *ChatUsecase {
	u.toolRegistry = registry
	return u
}

// WithKnowledgeRetriever installs the shared version-scoped retrieval adapter.
func (u *ChatUsecase) WithKnowledgeRetriever(search KnowledgeRetriever) *ChatUsecase {
	u.knowledge = search
	return u
}

// Chat loads confirmed character persona, builds the Eino agent, and runs it.
func (u *ChatUsecase) Chat(ctx context.Context, in ChatInput) (ChatOutput, error) {
	active, err := u.activeConfig(ctx, in)
	if err != nil {
		return ChatOutput{}, err
	}
	releaseMemory := u.beginMemoryTurn(ctx, &in, active.Character.ID)
	defer releaseMemory()
	reply, scope, err := u.runChat(ctx, in, active, nil)
	if err != nil {
		return ChatOutput{}, err
	}
	if err := ctx.Err(); err != nil {
		return ChatOutput{}, err
	}
	return u.completeChat(in, active, scope, reply), nil
}

func (u *ChatUsecase) activeConfig(ctx context.Context, in ChatInput) (domain.PublishedDeviceConfig, error) {
	if err := validateChatInput(ctx, in); err != nil {
		return domain.PublishedDeviceConfig{}, err
	}
	if u == nil || u.configs == nil || u.model == nil {
		return domain.PublishedDeviceConfig{}, apperr.New(apperr.ErrInternalServer, "Demo LLM is not configured")
	}
	return u.configs.Get(ctx, in.DeviceTypeID)
}

func (u *ChatUsecase) runChat(ctx context.Context, in ChatInput, active domain.PublishedDeviceConfig, emit func(string) error) (string, memory.Scope, error) {
	in = bindConversationCharacter(in, active.Character.ID)
	scope, recalled, err := u.recallMemory(ctx, in.Remember, active.Character.ID)
	if err != nil {
		return "", scope, err
	}
	in.currentView = u.deviceViewTool(ctx, active)
	tools, knowledge, err := u.resolveTurnTools(ctx, in, active, scope)
	if err != nil {
		return "", scope, err
	}
	if in.currentView != nil {
		tools = append(tools, in.currentView)
	}
	handlers, err := demoSkillHandlers(ctx, active.Skills)
	if err != nil {
		return "", scope, err
	}
	compiled, err := u.compileRuntimePrompt(ctx, in, active, recalled, knowledge, tools)
	if err != nil {
		return "", scope, err
	}
	toolCallingAllowed := len(tools) > 0 || len(handlers) > 0
	iterations := 1
	if toolCallingAllowed {
		iterations = 4
	}
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name: "character_demo", Model: u.model, Instruction: compiled.Instruction,
		MaxIterations: iterations,
		ToolsConfig:   adk.ToolsConfig{ToolsNodeConfig: newDemoToolsConfig(tools)},
		Handlers:      handlers,
	})
	if err != nil {
		return "", scope, fmt.Errorf("initialize eino demo agent: %w", err)
	}
	ObserveConfiguredModelOptions(ctx, u.modelOptions)
	runCtx := ctx
	if !IsDeviceReply(ctx) {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, demoModelTimeout)
		defer cancel()
	}
	emit = observeReplyText(runCtx, emit)
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent, EnableStreaming: emit != nil || in.controlReply != nil})
	reply, err := collectAgentReply(runCtx, runner, compiled.Messages, emit, in.controlReply, toolCallingAllowed)
	if err != nil {
		return "", scope, err
	}
	if err := runCtx.Err(); err != nil {
		return "", scope, err
	}
	if strings.TrimSpace(reply) == "" && in.deviceControls.count() == 0 {
		return "", scope, apperr.New(apperr.ErrInternalServer, "Demo model returned an empty answer")
	}
	return reply, scope, nil
}

func (u *ChatUsecase) completeChat(in ChatInput, active domain.PublishedDeviceConfig, scope memory.Scope, reply string) ChatOutput {
	return ChatOutput{
		DeviceTypeID: in.DeviceTypeID, CharacterName: active.Character.Name,
		Reply: reply, MemoryQueued: u.rememberReply(in, scope, reply),
	}
}

func (u *ChatUsecase) recallMemory(ctx context.Context, enabled bool, characterID int64) (memory.Scope, string, error) {
	if !enabled {
		return memory.Scope{}, "", nil
	}
	if u.memory == nil {
		return memory.Scope{}, "", apperr.New(apperr.ErrInternalServer, "demo memory is not configured")
	}
	ownerID, err := requestctx.RequireUserID(ctx)
	if err != nil {
		return memory.Scope{}, "", err
	}
	scope := memory.Scope{OwnerID: ownerID, CharacterID: characterID}
	return scope, u.memory.recallInstruction(ctx, scope), nil
}

func (u *ChatUsecase) rememberReply(in ChatInput, scope memory.Scope, reply string) bool {
	if !in.Remember || in.memoryLease == nil || strings.TrimSpace(reply) == "" {
		return false
	}
	turn := memory.Exchange{
		Scope: scope, SessionID: in.SessionID,
		User: strings.TrimSpace(in.Message), Assistant: reply,
	}
	queued := u.memory.rememberAfterDelivery(turn, in.memoryLease, in.memoryDelivery)
	if !queued {
		log.Warn().Msg("demo memory write not admitted; conversation not stored")
	}
	return queued
}

func toolSelectionOptions(enabled bool) []adk.AgentRunOption {
	if !enabled {
		return nil
	}
	return []adk.AgentRunOption{adk.WithChatModelOptions([]model.Option{
		model.WithAgenticToolChoice(&schema.AgenticToolChoice{Type: schema.ToolChoiceAllowed}),
	})}
}

func collectAgentReply(ctx context.Context, runner *adk.TypedRunner[*schema.AgenticMessage], messages []*schema.AgenticMessage, emit func(string) error, controlled *controlReplyOutput, toolCallingAllowed bool) (string, error) {
	// Cancel the agent as soon as any consumer (including TTS) fails.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if controlled != nil {
		controlled.deferDevice = toolCallingAllowed
	}
	opts := toolSelectionOptions(toolCallingAllowed)
	observer := observerFrom(ctx)
	var handler *executionCallbacks
	if observer != nil {
		handler = &executionCallbacks{observer: observer, runCtx: ctx}
		opts = append(opts, adk.WithCallbacks(handler))
	}
	events, stop := runner.RunWithConsumerCancellation(ctx, messages, opts...)
	defer func() {
		cancel()
		stop()
	}()
	reply, err := readAgentEvents(ctx, events, emit, controlled)
	if err != nil {
		return "", err
	}
	if handler != nil {
		handler.streams.Wait()
	}
	return reply, ctx.Err()
}

func readAgentEvents(ctx context.Context, events *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.AgenticMessage]], emit func(string) error, controlled *controlReplyOutput) (string, error) {
	var reply strings.Builder
	var correctingArguments bool
	for {
		event, ok := events.NextWithContext(ctx)
		if !ok {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			break
		}
		if event.Err != nil {
			closeReceivedAgentStream(event)
			return "", fmt.Errorf("eino demo agent: %w", event.Err)
		}
		if err := ctx.Err(); err != nil {
			closeReceivedAgentStream(event)
			return "", err
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		output := event.Output.MessageOutput
		if output.AgenticRole == schema.AgenticRoleTypeUser {
			correction, err := readArgumentCorrection(ctx, output)
			if err != nil {
				return "", err
			}
			correctingArguments = correctingArguments || correction
			continue
		}
		var part string
		var err error
		if controlled != nil {
			part, err = controlled.read(ctx, output, emit, correctingArguments)
		} else {
			part, err = readAssistantMessage(ctx, output, emit, correctingArguments)
		}
		correctingArguments = false
		if err != nil {
			return "", err
		}
		if controlled != nil || strings.TrimSpace(part) != "" {
			reply.WriteString(part)
		}
	}
	return reply.String(), nil
}

// closeReceivedAgentStream releases an event already transferred to the caller.
// The Runner stop function owns only events that have not been received.
func closeReceivedAgentStream(event *adk.TypedAgentEvent[*schema.AgenticMessage]) {
	if event.Output != nil && event.Output.MessageOutput != nil {
		output := event.Output.MessageOutput
		if output.IsStreaming && output.MessageStream != nil {
			output.MessageStream.Close()
		}
	}
}

// Tool result events are user-role AgenticMessages, not spoken assistant text.
// Only our explicit schema rejection activates buffering of the next model event.
func readArgumentCorrection(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage]) (bool, error) {
	msg, err := output.GetMessageWithContext(ctx)
	if err != nil {
		return false, fmt.Errorf("read eino tool result: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if msg == nil {
		return false, nil
	}
	for _, block := range msg.ContentBlocks {
		if block == nil || block.FunctionToolResult == nil {
			continue
		}
		var result strings.Builder
		for _, part := range block.FunctionToolResult.Content {
			if part != nil && part.Text != nil {
				result.WriteString(part.Text.Text)
			}
		}
		if result.String() == httpToolArgumentFeedback {
			return true, nil
		}
	}
	return false, nil
}

func readAgentReply(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error) (string, error) {
	if output.IsStreaming {
		return readAgentStream(ctx, output, emit, false)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	msg, err := output.GetMessage()
	if err != nil {
		return "", fmt.Errorf("read eino agent output: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if msg == nil || msg.Role != schema.AgenticRoleTypeAssistant {
		return "", nil
	}
	if err := checkAgenticStatus(msg); err != nil {
		return "", err
	}
	if len(msg.ContentBlocks) > 0 {
		if err := reportDeviceReplyProgress(ctx); err != nil {
			return "", err
		}
	}
	if agenticHasToolCall(msg) {
		return "", nil
	}
	text := agenticAssistantText(msg)
	if emit != nil && text != "" {
		if err := emit(text); err != nil {
			return "", err
		}
	}
	return text, ctx.Err()
}

func readAgentStream(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error, bufferCorrection bool) (string, error) {
	reply, _, err := readAgentStreamStatus(ctx, output, emit, bufferCorrection)
	return reply, err
}

func readAgentStreamStatus(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error, bufferCorrection bool) (string, bool, error) {
	stream := output.MessageStream
	defer stream.Close()
	if output.AgenticRole != schema.AgenticRoleTypeAssistant {
		return "", false, nil
	}
	var reply strings.Builder
	toolCalling := false
	for {
		if err := ctx.Err(); err != nil {
			return "", toolCalling, err
		}
		msg, err := stream.RecvWithContext(ctx)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", toolCalling, ctxErr
		}
		if errors.Is(err, io.EOF) {
			text, finishErr := finishAgentStream(reply.String(), emit, bufferCorrection, toolCalling)
			if finishErr == nil {
				finishErr = ctx.Err()
			}
			return text, toolCalling, finishErr
		}
		if err != nil {
			return "", toolCalling, fmt.Errorf("read eino agent stream: %w", err)
		}
		if msg == nil {
			continue
		}
		if err := checkAgenticStatus(msg); err != nil {
			return "", toolCalling, err
		}
		if len(msg.ContentBlocks) > 0 {
			if err := reportDeviceReplyProgress(ctx); err != nil {
				return "", toolCalling, err
			}
		}
		// Ordinary turns stream immediately. A correction round is buffered until
		// we know whether it contains another tool call.
		toolCalling = toolCalling || agenticHasToolCall(msg)
		if toolCalling {
			continue
		}
		text := agenticAssistantText(msg)
		if text == "" {
			continue
		}
		reply.WriteString(text)
		if emit != nil && !bufferCorrection {
			if err := emit(text); err != nil {
				return "", toolCalling, err
			}
		}
	}
}

func finishAgentStream(reply string, emit func(string) error, bufferCorrection, toolCalling bool) (string, error) {
	if bufferCorrection && toolCalling {
		return "", nil
	}
	if bufferCorrection && emit != nil && reply != "" {
		if err := emit(reply); err != nil {
			return "", err
		}
	}
	return reply, nil
}

func validateChatInput(ctx context.Context, in ChatInput) error {
	if ctx == nil || in.DeviceTypeID <= 0 ||
		strings.TrimSpace(in.Message) == "" || len(in.Message) > maxDemoMessageLength ||
		len(in.History) > maxHistoryInputItems || len(in.Perception) > maxSpeechPerceptionSegments {
		return apperr.NewBadRequest("invalid Demo chat request")
	}
	if in.Remember {
		if _, err := uuid.Parse(in.SessionID); err != nil {
			return apperr.NewBadRequest("valid session_id is required when memory is enabled")
		}
	}
	historyBytes := 0
	for _, turn := range in.History {
		historyBytes += len(turn.Content)
		if (turn.Role != string(schema.User) && turn.Role != string(schema.Assistant)) ||
			strings.TrimSpace(turn.Content) == "" || historyBytes > maxHistoryInputBytes {
			return apperr.NewBadRequest("invalid chat history")
		}
	}
	return ctx.Err()
}

// ChatRuntime carries the pinned dependencies and model configuration for one turn.
type ChatRuntime struct {
	Model          model.AgenticModel
	VisionProvider VisionProvider
	ModelOptions   map[string]any
	Knowledge      KnowledgeRetriever
	Tools          *ToolRegistry
}

// ChatRuntimeResolver builds the executable dependencies of one new turn.
type ChatRuntimeResolver func(context.Context) (ChatRuntime, error)

// WithRuntimeResolver installs the request-scoped provider resolver.
func (u *ChatUsecase) WithRuntimeResolver(resolve ChatRuntimeResolver) *ChatUsecase {
	u.runtime = resolve
	return u
}

// Snapshot pins model, tools and knowledge for the whole turn. Memory keeps
// its original shared queue and receives the pinned model for extraction.
func (u *ChatUsecase) Snapshot(ctx context.Context) (*ChatUsecase, error) {
	if u == nil || u.runtime == nil {
		return u, nil
	}
	runtime, err := u.runtime(ctx)
	if err != nil {
		return nil, err
	}
	next := *u
	next.model, next.knowledge, next.toolRegistry = runtime.Model, runtime.Knowledge, runtime.Tools
	next.visionProvider = runtime.VisionProvider
	next.modelOptions = runtime.ModelOptions
	next.runtime = nil
	return &next, nil
}
