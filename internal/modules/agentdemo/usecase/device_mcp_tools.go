package usecase

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
)

type deviceMCPToolResolverKey struct{}

// DeviceMCPTool is one native MCP tool exposed by an authenticated device
// connection. Its callback owns the connection-local transport and turn fence.
type DeviceMCPTool struct {
	name        string
	description string
	inputSchema json.RawMessage
	call        func(context.Context, json.RawMessage) (string, error)
}

// NewDeviceMCPTool creates an executable Eino tool from a discovered MCP
// definition. The callback is never exposed to the model.
func NewDeviceMCPTool(name, description string, inputSchema json.RawMessage, call func(context.Context, json.RawMessage) (string, error)) (*DeviceMCPTool, error) {
	if name == "" || call == nil || len(inputSchema) == 0 || !json.Valid(inputSchema) {
		return nil, fmt.Errorf("invalid device MCP tool definition")
	}
	return &DeviceMCPTool{
		name: name, description: description, inputSchema: bytesClone(inputSchema), call: call,
	}, nil
}

// WithDeviceMCPTools installs a connection-local resolver. Ordinary web
// requests do not set this value and therefore never receive device tools.
func WithDeviceMCPTools(ctx context.Context, resolve func() []tool.BaseTool) context.Context {
	if resolve == nil {
		return ctx
	}
	return context.WithValue(ctx, deviceMCPToolResolverKey{}, resolve)
}

func deviceMCPTools(ctx context.Context) []tool.BaseTool {
	resolve, _ := ctx.Value(deviceMCPToolResolverKey{}).(func() []tool.BaseTool)
	if resolve == nil {
		return nil
	}
	return resolve()
}

func (t *DeviceMCPTool) Info(context.Context) (*schema.ToolInfo, error) {
	var parsed jsonschema.Schema
	if err := json.Unmarshal(t.inputSchema, &parsed); err != nil {
		return nil, fmt.Errorf("parse MCP tool %q input schema: %w", t.name, err)
	}
	return &schema.ToolInfo{
		Name: t.name, Desc: t.description,
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parsed),
	}, nil
}

func (t *DeviceMCPTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	args := json.RawMessage(argumentsInJSON)
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if !json.Valid(args) {
		return "", fmt.Errorf("invalid arguments for device MCP tool %q", t.name)
	}
	return t.call(ctx, args)
}

func bytesClone(raw []byte) []byte {
	return append([]byte(nil), raw...)
}
