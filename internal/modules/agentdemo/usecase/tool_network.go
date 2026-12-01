package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/cloudwego/eino/schema"
)

const (
	weatherToolName   = "get_weather"
	webSearchToolName = "web_search"
	maxQueryBytes     = 500
	maxNetworkBody    = 64 << 10
)

func queryToolInfo(name, desc, field, fieldDesc string) *schema.ToolInfo {
	return &schema.ToolInfo{
		Name: name, Desc: desc,
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			field: {Type: schema.String, Desc: fieldDesc, Required: true},
		}),
	}
}

func parseNetworkQuery(args, field string) (string, bool) {
	var fields map[string]string
	if len(args) > 2048 || json.Unmarshal([]byte(args), &fields) != nil || len(fields) != 1 {
		return "", false
	}
	value := strings.TrimSpace(fields[field])
	return value, value != "" && len(value) <= maxQueryBytes
}

type networkHTTPError int

func (e networkHTTPError) Error() string {
	return fmt.Sprintf("network provider HTTP status %d", int(e))
}

// Observe only the transport request and status, never the URL, headers or
// response body. Tool feedback and response parsing remain unchanged.
func doObservedToolRequest(ctx context.Context, client *http.Client, request *http.Request) (*http.Response, error) {
	stage := startExecutionStage(ctx, "tool_network", "Network tool HTTP request", "")
	response, err := client.Do(request)
	if err != nil {
		stage.finish("", err)
		return nil, err
	}
	var statusErr error
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		statusErr = networkHTTPError(response.StatusCode)
	}
	stage.finish(fmt.Sprintf("HTTP status: %d", response.StatusCode), statusErr)
	return response, nil
}

func readNetworkJSON(ctx context.Context, client *http.Client, request *http.Request, output any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	response, err := doObservedToolRequest(ctx, client, request)
	if err != nil {
		return fmt.Errorf("network tool request failed: %w", err)
	}
	defer func() {
		if closeErr := response.Body.Close(); closeErr != nil {
			client.CloseIdleConnections()
		}
	}()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return errors.New("network tool provider rejected request")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxNetworkBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxNetworkBody {
		return errors.New("network tool response too large")
	}
	return json.Unmarshal(body, output)
}

func networkToolFailure(ctx context.Context, feedback string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return feedback, nil
}
