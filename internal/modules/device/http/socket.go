package devicehttp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const handshakeTimeout = 5 * time.Second

// SocketHandler authenticates the hardware independently of administrator sessions.
type SocketHandler struct {
	authenticate  func(context.Context, string, string) (domain.Instance, error)
	checkConfig   func(context.Context, int64) error
	recognize     deviceRecognizer
	reply         deviceReply
	connectionURL string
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

// RegisterSocket mounts the separately authenticated device endpoint.
func RegisterSocket(group *echo.Group, h *SocketHandler) {
	group.GET(deviceWSPath, h.Connect)
	group.GET(deviceConfigPath, h.ConnectionConfig)
	group.POST(deviceConfigPath, h.ConnectionConfig)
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
	defer func() {
		if err := conn.Close(); err != nil {
			log.Debug().Err(err).Msg("close device socket")
		}
	}()
	h.serve(req.Context(), conn, device.DeviceTypeID)
	return nil
}

func (h *SocketHandler) serve(ctx context.Context, conn *websocket.Conn, deviceTypeID int64) {
	sessionID := negotiate(conn)
	if sessionID == "" {
		return
	}
	if h.recognize == nil {
		closeDeviceSocket(conn, websocket.CloseTryAgainLater, "voice runtime not connected")
		return
	}
	session := deviceCaptureSession{conn: conn, sessionID: sessionID, deviceTypeID: deviceTypeID, recognize: h.recognize, reply: h.reply}
	session.run(ctx)
}

func negotiate(conn *websocket.Conn) string {
	conn.SetReadLimit(xiaozhi.MaxHelloBytes)
	if err := conn.SetReadDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return ""
	}
	kind, data, err := conn.ReadMessage()
	if err != nil {
		return ""
	}
	if _, err := xiaozhi.ParseHello(data); kind != websocket.TextMessage || err != nil {
		closeDeviceSocket(conn, websocket.ClosePolicyViolation, "invalid device hello")
		return ""
	}
	reply, err := xiaozhi.ServerHello(uuid.NewString(), xiaozhi.PlaybackRate, xiaozhi.PlaybackFrameDuration)
	if err != nil {
		return ""
	}
	if err := conn.SetWriteDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return ""
	}
	if err := conn.WriteJSON(reply); err != nil {
		return ""
	}
	return reply.SessionID
}

func closeDeviceSocket(conn *websocket.Conn, code int, reason string) {
	if err := conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(handshakeTimeout)); err != nil {
		log.Debug().Err(err).Msg("write device socket close")
	}
}
