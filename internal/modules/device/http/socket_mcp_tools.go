package devicehttp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

// mcpTools returns only the complete directory for the active authenticated
// device turn. Discovery and execution stay connection-local, so web Agent
// requests cannot see or invoke these tools.
func (s *deviceCaptureSession) mcpTools(turn *xiaozhi.Turn) []tool.BaseTool {
	if turn == nil || !s.turns.IsActive(turn) {
		return nil
	}
	directory := s.mcpDirectory.Load()
	if directory == nil {
		return nil
	}
	names := make([]string, 0, len(directory.tools))
	for name := range directory.tools {
		names = append(names, name)
	}
	slices.Sort(names)
	tools := make([]tool.BaseTool, 0, len(names))
	for _, name := range names {
		definition := directory.tools[name]
		toolName := definition.Name
		entry, err := agent.NewDeviceMCPTool(toolName, strings.TrimSpace(definition.Description), definition.InputSchema,
			func(ctx context.Context, args json.RawMessage) (string, error) {
				return s.invokeMCPTool(ctx, turn, toolName, args)
			})
		if err == nil {
			tools = append(tools, entry)
		}
	}
	return tools
}

func (s *deviceCaptureSession) invokeMCPTool(ctx context.Context, turn *xiaozhi.Turn, name string, args json.RawMessage) (string, error) {
	if turn == nil || !s.turns.IsActive(turn) {
		return "", context.Canceled
	}
	reply, err := s.mcpCalls.Call(ctx, &s.turns, turn, s.sessionID, name, args, time.Now(), s.writeMCP)
	if err != nil {
		return "", err
	}
	return reply.ToolResult()
}
