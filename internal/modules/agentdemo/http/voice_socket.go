package agentdemohttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/NSObjects/go-speech/speecherr"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const liveASRTimeout = 45 * time.Second

type asrSocketEvent struct {
	Type  string            `json:"type"`
	Text  string            `json:"text,omitempty"`
	Error *asrSocketFailure `json:"error,omitempty"`
}

// A browser WebSocket cannot send the usual CSRF header. Require an explicit
// same-origin host rather than accepting cross-site cookie-authenticated calls.
func liveASROrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && (origin.Scheme == "https" || origin.Scheme == "http") &&
		origin.Host != "" && strings.EqualFold(origin.Host, r.Host)
}

// LiveASR streams one microphone turn through the existing voice usecase.
func (h *VoiceHandler) LiveASR(c *echo.Context) error {
	format := c.QueryParam("format")
	if format != "ogg" && format != "webm" {
		return apperr.NewBadRequest("expected Ogg or WebM Opus")
	}
	if !liveASROrigin(c.Request()) {
		return apperr.NewBadRequest("invalid WebSocket origin")
	}
	upgrader := websocket.Upgrader{CheckOrigin: liveASROrigin}
	conn, err := upgrader.Upgrade(c.Response(), c.Request(), nil)
	if err != nil {
		// Upgrade writes its own HTTP error on failure.
		return nil
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			log.Debug().Err(closeErr).Msg("close live ASR socket")
		}
	}()
	conn.SetReadLimit(maxDemoOpusRequestBytes)
	if err := conn.SetReadDeadline(time.Now().Add(liveASRTimeout)); err != nil {
		return nil
	}
	if !h.voice.SupportsLiveOpus() {
		writeASREvent(conn, asrSocketEvent{Type: "batch"})
		return nil
	}
	if !writeASREvent(conn, asrSocketEvent{Type: "ready"}) {
		return nil
	}
	input := &socketAudioReader{conn: conn}
	requestID := uuid.NewString()
	// Do not start FFmpeg or cloud ASR until a binary audio frame arrives.
	// A failed handshake or abandoned capture is a transport error, not an
	// invalid WebM or Opus header.
	if err := input.readFrame(); err != nil {
		log.Warn().Err(err).Str("asr_request_id", requestID).Str("format", format).Msg("live ASR ended before first audio frame")
		writeASREvent(conn, asrSocketEvent{Type: streamEventError, Error: describeASRFailure(err, requestID, "capture")})
		return nil
	}
	text, err := h.voice.RecognizeLiveCapture(c.Request().Context(), input, format)
	if err != nil {
		log.Warn().Err(err).AnErr("socket_read_error", input.readErr).Str("asr_request_id", requestID).Str("format", format).Int("audio_bytes", input.total).Msg("demo live ASR failed")
		writeASREvent(conn, asrSocketEvent{Type: streamEventError, Error: describeASRFailure(err, requestID, "recognition")})
		return nil
	}
	writeASREvent(conn, asrSocketEvent{Type: streamEventDone, Text: text})
	return nil
}

// asrSocketFailure is a safe diagnostic envelope. Never copy a vendor's
// raw error text, HTTP headers or request body into browser responses.
type asrSocketFailure struct {
	RequestID  string `json:"request_id"`
	Stage      string `json:"stage"`
	Code       string `json:"code"`
	Provider   string `json:"provider,omitempty"`
	Operation  string `json:"operation,omitempty"`
	RemoteCode string `json:"remote_code,omitempty"`
	Message    string `json:"message"`
}

var diagnosticCode = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,64}$")

func safeDiagnosticCode(value string) string {
	if diagnosticCode.MatchString(value) {
		return value
	}
	return ""
}

func describeASRFailure(err error, requestID, stage string) *asrSocketFailure {
	out := &asrSocketFailure{RequestID: requestID, Stage: stage, Code: "internal", Message: "ASR processing failed; check server log with request ID"}
	var provider *speecherr.Error
	switch {
	case errors.As(err, &provider):
		out.Code = safeDiagnosticCode(string(provider.Code))
		out.Provider = safeDiagnosticCode(provider.Provider)
		out.Operation = safeDiagnosticCode(provider.Operation)
		out.RemoteCode = safeDiagnosticCode(provider.RemoteCode)
		out.Message = "Speech provider request failed"
	case errors.Is(err, context.DeadlineExceeded):
		out.Code, out.Message = "timeout", "ASR timed out"
	case errors.Is(err, context.Canceled):
		out.Code, out.Message = "canceled", "ASR canceled"
	case stage == "capture":
		out.Code, out.Message = "capture_failed", "No valid microphone audio frame received"
	default:
		if app, ok := apperr.Parse(err); ok && app.Code() == apperr.ErrBadRequest {
			out.Code, out.Message = "invalid_audio", app.Message()
		}
	}
	return out
}

func writeASREvent(conn *websocket.Conn, event asrSocketEvent) bool {
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return false
	}
	if err := conn.WriteJSON(event); err != nil {
		log.Debug().Err(err).Msg("write live ASR event")
		return false
	}
	return true
}

type socketAudioReader struct {
	conn    *websocket.Conn
	pending []byte
	total   int
	ended   bool
	readErr error
}

func (r *socketAudioReader) Read(p []byte) (int, error) {
	if r.ended {
		return 0, io.EOF
	}
	if len(r.pending) == 0 {
		if err := r.readFrame(); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *socketAudioReader) readFrame() error {
	kind, data, err := r.conn.ReadMessage()
	if err != nil {
		r.readErr = err
		return err
	}
	if kind == websocket.TextMessage && string(data) == "end" {
		r.ended = true
		return io.EOF
	}
	if kind != websocket.BinaryMessage || len(data) == 0 || len(data) > maxDemoOpusRequestBytes-r.total {
		r.readErr = errors.New("invalid live ASR audio message")
		return r.readErr
	}
	r.total += len(data)
	r.pending = data
	return nil
}

// Interrupt a blocked input read when the streaming remuxer fails. Net.Conn
// deadlines can be changed concurrently with reads.
func (r *socketAudioReader) Close() error {
	return r.conn.UnderlyingConn().SetReadDeadline(time.Now())
}
