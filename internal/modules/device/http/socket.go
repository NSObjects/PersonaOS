package devicehttp

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	handshakeTimeout = 5 * time.Second
	deviceWSPath     = "/device/ws"
)

// SocketHandler authenticates the hardware independently of administrator sessions.
type SocketHandler struct {
	authenticate func(context.Context, string, string) (domain.Instance, error)
	checkConfig  func(context.Context, int64) error
	visionConfig func(context.Context, int64) (catalog.PublishedDeviceConfig, error)
	visionURL    string

	// Serializes managed policy/credential mutations with final vision
	// authority checks and frame commits in this single-process runtime.
	visionAuthority sync.RWMutex

	recognize    deviceRecognizer
	reply        deviceReply
	warmup       func(context.Context, int64) func()
	logVoiceText bool
	connections  connectionRegistry
	traces       deviceTraceStore
}

// NewSocket constructs the hardware connection boundary.
func NewSocket(authenticate func(context.Context, string, string) (domain.Instance, error), checkConfig func(context.Context, int64) error) *SocketHandler {
	return &SocketHandler{authenticate: authenticate, checkConfig: checkConfig}
}

// WithRecognition connects the shared speech runtime before route registration.
func (h *SocketHandler) WithRecognition(recognize deviceRecognizer) *SocketHandler {
	h.recognize = recognize
	return h
}

// WithReply connects the shared streaming Agent and TTS runtime.
func (h *SocketHandler) WithReply(reply deviceReply) *SocketHandler {
	h.reply = reply
	return h
}

// WithTTSWarmup connects optional, capability-gated speech preparation.
func (h *SocketHandler) WithTTSWarmup(warmup func(context.Context, int64) func()) *SocketHandler {
	h.warmup = warmup
	return h
}

// WithVoiceTextLogging enables bounded text previews in device voice logs.
func (h *SocketHandler) WithVoiceTextLogging(enabled bool) *SocketHandler {
	h.logVoiceText = enabled
	return h
}

// WithVisionConfig wires the authoritative published snapshot reader.
// Vision negotiation requires this reader and a trusted device WebSocket endpoint.
func (h *SocketHandler) WithVisionConfig(load func(context.Context, int64) (catalog.PublishedDeviceConfig, error), websocketURL string) *SocketHandler {
	h.visionConfig = load
	h.visionURL = websocketURL
	return h
}

// LockVisionAuthority serializes a managed publication or credential mutation
// with final vision authorization and commit. The caller holds it across the
// DB transaction and local invalidation, never audit, response or device IO.
func (h *SocketHandler) LockVisionAuthority() func() {
	h.visionAuthority.Lock()
	return h.visionAuthority.Unlock
}

// ApplyVisionConfig invalidates previous image revisions on local online
// leases after a successful configuration commit. No network writes occur.
func (h *SocketHandler) ApplyVisionConfig(snapshot catalog.PublishedDeviceConfig) {
	h.connections.applyVisionConfig(snapshot)
}

// DeviceSessionV2Ready reports whether both speech runtimes are wired.
// Runtime wiring is immutable after route registration.
func (h *SocketHandler) DeviceSessionV2Ready() bool {
	return h != nil && h.recognize != nil && h.reply != nil
}

// visionReady reports support for the camera protocol, not permission to
// capture. A disabled published policy must still be able to enable an
// already connected camera without a new Hello.
func (h *SocketHandler) visionReady() bool {
	if !h.DeviceSessionV2Ready() || h.authenticate == nil || h.visionConfig == nil {
		return false
	}
	_, err := vision.UploadURL(h.visionURL)
	return err == nil
}

// RecentTraces returns recent completed diagnostics for the specified device.
func (h *SocketHandler) RecentTraces(id int64) []DeviceTrace {
	return h.traces.list(id)
}

// Disconnect cancels the local connection after a committed credential revocation.
func (h *SocketHandler) Disconnect(id int64) {
	h.connections.disconnect(id)
}

// RegisterSocket mounts the separately authenticated device endpoint.
func RegisterSocket(group *echo.Group, h *SocketHandler) {
	group.GET(deviceWSPath, h.Connect)
	group.POST(visionFramePath, h.UploadVisionFrame)
}

// Connect authenticates the hardware and negotiates firmware V1.
func (h *SocketHandler) Connect(c *echo.Context) error {
	if h == nil || h.authenticate == nil || h.checkConfig == nil {
		return apperr.New(apperr.ErrInternalServer, "device socket unavailable")
	}
	req := c.Request()
	if req.Header.Get("Origin") != "" {
		return apperr.NewBadRequest("browser origin is not supported")
	}
	credentials, err := xiaozhi.ParseCredentials(req.Header)
	if errors.Is(err, xiaozhi.ErrUnsupportedVersion) {
		return apperr.NewBadRequest("unsupported device protocol version")
	}
	if err != nil {
		return apperr.NewUnauthorized()
	}
	device, err := h.authenticate(req.Context(), credentials.MAC, credentials.Token)
	if err != nil {
		return err
	}
	if err := h.checkConfig(req.Context(), device.DeviceTypeID); err != nil {
		return err
	}
	return h.connectAuthorized(c, device, credentials)
}

func (h *SocketHandler) connectAuthorized(c *echo.Context, device domain.Instance, credentials xiaozhi.Credentials) error {
	req := c.Request()
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	lease, err := h.connections.acquire(device.ID, ctx, cancel)
	if err != nil {
		return err
	}
	defer h.connections.release(device.ID, lease)
	// Close the race between initial authentication and lease acquisition.
	if err := h.authorize(ctx, device, credentials); err != nil {
		return err
	}
	upgrader := websocket.Upgrader{
		HandshakeTimeout: handshakeTimeout,
		CheckOrigin: func(r *http.Request) bool {
			return r.Header.Get("Origin") == ""
		},
	}
	conn, err := upgrader.Upgrade(c.Response(), req, nil)
	if err != nil {
		return nil
	}
	defer closeSocket(conn)
	stop := context.AfterFunc(ctx, func() { closeSocket(conn) })
	defer stop()
	h.serve(ctx, conn, device, credentials, lease)
	return nil
}

func (h *SocketHandler) serve(ctx context.Context, conn *websocket.Conn, device domain.Instance, credentials xiaozhi.Credentials, lease *connectionLease) {
	sessionID, features := negotiate(conn, h.DeviceSessionV2Ready(), h.visionReady())
	if sessionID == "" {
		return
	}
	if h.recognize == nil {
		closeDeviceSocket(conn, websocket.CloseTryAgainLater, "voice runtime not connected")
		return
	}
	session := deviceCaptureSession{
		conn: conn, sessionID: sessionID, deviceID: device.ID, deviceTypeID: device.DeviceTypeID,
		recognize: h.recognize, reply: h.reply, warmup: h.warmup, traces: &h.traces, logVoiceText: h.logVoiceText,
		authorize: func(ctx context.Context) error {
			return h.authorize(ctx, device, credentials)
		},
	}
	if features.Features != nil && features.Features.DeviceSessionV2 {
		session.heartbeat = newSessionHeartbeat(time.Now())
		session.conversationState = xiaozhi.NewConversationState(sessionID)
	} else {
		session.conversation = agent.NewDeviceConversation(sessionID, device.DeviceTypeID)
	}
	session.expressions = features.Expressions
	session.mcpEnabled = features.Features != nil && features.Features.MCP
	if session.mcpEnabled {
		conn.SetReadLimit(xiaozhi.MaxMCPBytes)
	}
	h.runDeviceSession(ctx, &session, device, features, lease)
}

func (h *SocketHandler) authorize(ctx context.Context, device domain.Instance, credentials xiaozhi.Credentials) error {
	current, err := h.authenticate(ctx, credentials.MAC, credentials.Token)
	if err != nil {
		return err
	}
	if current.ID != device.ID || current.DeviceTypeID != device.DeviceTypeID {
		return apperr.NewUnauthorized()
	}
	return h.checkConfig(ctx, current.DeviceTypeID)
}

func closeSocket(conn *websocket.Conn) {
	if err := conn.Close(); err != nil {
		log.Debug().Err(err).Msg("close device socket")
	}
}

func negotiate(conn *websocket.Conn, sessionV2Ready, visionReady bool) (string, xiaozhi.Hello) {
	conn.SetReadLimit(xiaozhi.MaxHelloBytes)
	if err := conn.SetReadDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return "", xiaozhi.Hello{}
	}
	kind, data, err := conn.ReadMessage()
	if err != nil {
		return "", xiaozhi.Hello{}
	}
	hello, err := xiaozhi.ParseHello(data)
	if kind != websocket.TextMessage || err != nil {
		closeDeviceSocket(conn, websocket.ClosePolicyViolation, "invalid device hello")
		return "", xiaozhi.Hello{}
	}
	reply, err := xiaozhi.ServerHello(uuid.NewString(), xiaozhi.PlaybackRate, xiaozhi.PlaybackFrameDuration)
	if err != nil {
		return "", xiaozhi.Hello{}
	}
	reply.Features = xiaozhi.NegotiateSessionFeatures(hello.Features, sessionV2Ready, visionReady)
	if err := conn.SetWriteDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return "", xiaozhi.Hello{}
	}
	if err := conn.WriteJSON(reply); err != nil {
		return "", xiaozhi.Hello{}
	}
	// Preserve advertised legacy MCP/expressions, but expose only the
	// negotiated session features to the runtime.
	if hello.Features != nil {
		hello.Features.DeviceSessionV2 = reply.Features != nil && reply.Features.DeviceSessionV2
		hello.Features.VisionJPEG = reply.Features != nil && reply.Features.VisionJPEG
	}
	return reply.SessionID, hello
}

func closeDeviceSocket(conn *websocket.Conn, code int, reason string) {
	if err := conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(handshakeTimeout)); err != nil {
		log.Debug().Err(err).Msg("write device socket close")
	}
}
