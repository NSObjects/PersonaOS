package usecase

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"

	"github.com/NSObjects/go-speech/speecherr"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// ExecutionFailure is the safe, transport-independent diagnostic record.
// RequestID identifies a diagnostic in server logs, not a vendor request.
type ExecutionFailure struct {
	RequestID  string          `json:"request_id"`
	Stage      string          `json:"stage"`
	Code       string          `json:"code"`
	Provider   string          `json:"provider,omitempty"`
	Operation  string          `json:"operation,omitempty"`
	RemoteCode string          `json:"remote_code,omitempty"`
	HTTPStatus int             `json:"http_status,omitempty"`
	Message    string          `json:"message"`
	ASR        *ASRDiagnostics `json:"asr,omitempty"`
}

const (
	failureCodeTimeout         = "timeout"
	failureCodeUnavailable     = "unavailable"
	failureCodeInvalidArgument = "invalid_argument"
)

var diagnosticCode = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,64}$")

func safeDiagnosticCode(value string) string {
	if diagnosticCode.MatchString(value) {
		return value
	}
	return ""
}

// DescribeExecutionFailure preserves known typed errors. Never serialize a
// raw error string, headers, URL, request body or provider response here.
func DescribeExecutionFailure(err error, requestID, stage string) *ExecutionFailure {
	if err == nil {
		return nil
	}
	if requestID == "" {
		requestID = uuid.NewString()
	}
	out := &ExecutionFailure{RequestID: requestID, Stage: stage, Code: "internal", Message: "Execution failed; check server log with request ID"}
	if asrEmptyResultFailure(out, err) {
		return out
	}
	var speech *speecherr.Error
	var model *openai.Error
	var networkHTTP networkHTTPError
	switch {
	case errors.As(err, &speech):
		if code := safeDiagnosticCode(string(speech.Code)); code != "" {
			out.Code = code
		}
		out.Provider = safeDiagnosticCode(speech.Provider)
		out.Operation = safeDiagnosticCode(speech.Operation)
		out.RemoteCode = safeDiagnosticCode(speech.RemoteCode)
		out.Message = "Speech provider request failed"
	case errors.As(err, &model):
		out.Code = httpFailureCode(model.StatusCode)
		out.Operation = "request"
		out.RemoteCode = safeDiagnosticCode(model.Code)
		out.HTTPStatus = model.StatusCode
		out.Message = "Model API request failed"
	case errors.As(err, &networkHTTP):
		out.Code = httpFailureCode(int(networkHTTP))
		out.Operation = "request"
		out.HTTPStatus = int(networkHTTP)
		out.Message = "Network tool provider rejected request"
	default:
		classifyLocalFailure(out, err)
	}
	return out
}

func classifyLocalFailure(out *ExecutionFailure, err error) {
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		out.Code, out.Message = "canceled", "Execution canceled"
	case errors.Is(err, context.DeadlineExceeded):
		out.Code, out.Message = failureCodeTimeout, "Execution timed out"
	case errors.As(err, &network):
		out.Code, out.Message = failureCodeUnavailable, "Network request failed"
		if network.Timeout() {
			out.Code, out.Message = failureCodeTimeout, "Network request timed out"
		}
	case out.Stage == "asr_config":
		out.Code, out.Message = failureCodeInvalidArgument, "ASR configuration failed; check provider settings"
	case out.Stage == "capture":
		out.Code, out.Message = "capture_failed", "No valid microphone audio frame received"
	default:
		if app, ok := apperr.Parse(err); ok && app.Code() == apperr.ErrBadRequest {
			out.Code, out.Message = failureCodeInvalidArgument, app.Message()
		}
	}
}

func httpFailureCode(status int) string {
	switch {
	case status == 401 || status == 403:
		return "unauthorized"
	case status == 429:
		return "rate_limited"
	case status == 408 || status == 504:
		return failureCodeTimeout
	case status >= 500:
		return failureCodeUnavailable
	case status >= 400:
		return failureCodeInvalidArgument
	default:
		return "internal"
	}
}

// LogExecutionFailure records the same correlation ID as the client. The
// typed code is safe to log; raw vendor responses may include credentials.
func LogExecutionFailure(failure *ExecutionFailure, err error) {
	if failure == nil {
		return
	}
	log.Warn().Interface("execution_failure", failure).Str("error_type", fmt.Sprintf("%T", err)).Msg("demo execution diagnostic")
}

func toolFeedbackFailure(kind, output string) *ExecutionFailure {
	if kind != executionTool && kind != "tool_policy" {
		return nil
	}
	code := ""
	switch output {
	case httpToolArgumentFeedback:
		code = "invalid_arguments"
	case networkFailure, weatherFailure, webSearchFailure:
		code = failureCodeUnavailable
	case knowledgeUnavailable:
		code = "knowledge_unavailable"
	case toolBudgetFeedback:
		code = "tool_budget_exhausted"
	case unknownToolFeedback:
		code = "unknown_tool"
	default:
		return nil
	}
	return &ExecutionFailure{RequestID: uuid.NewString(), Stage: kind, Code: code, Message: "Tool returned a failure result"}
}
