package agentdemohttp

import (
	"context"
	"io"
	"strconv"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const browserVoiceTimeout = 100 * time.Second

// LiveVoice carries a complete browser voice turn on one authenticated
// same-origin socket. Firmware uses its own adapter to the same RunSpeech.
func (h *Handler) LiveVoice(c *echo.Context) error {
	format := c.QueryParam("format")
	id, err := strconv.ParseInt(c.QueryParam("device_type_id"), 10, 64)
	if err != nil || id <= 0 || (format != "ogg" && format != "webm") {
		return apperr.NewBadRequest("invalid voice capture")
	}
	if !liveASROrigin(c.Request()) {
		return apperr.NewBadRequest("invalid WebSocket origin")
	}
	upgrader := websocket.Upgrader{CheckOrigin: liveASROrigin}
	conn, err := upgrader.Upgrade(c.Response(), c.Request(), nil)
	if err != nil {
		return nil
	}
	defer func() {
		if err := conn.Close(); err != nil {
			log.Debug().Err(err).Msg("close browser voice socket")
		}
	}()
	conn.SetReadLimit(maxDemoOpusRequestBytes)
	if err := conn.SetReadDeadline(time.Now().Add(browserVoiceTimeout)); err != nil {
		return nil
	}
	if err := h.voice.ASRConfigurationError(); err != nil {
		writeASREvent(conn, asrSocketEvent{Type: streamEventError, Error: usecase.DescribeExecutionFailure(err, "", "asr_config")})
		return nil
	}
	if !h.voice.SupportsLiveOpus() {
		writeASREvent(conn, asrSocketEvent{Type: "batch"})
		return nil
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), browserVoiceTimeout)
	defer cancel()
	turn, err := h.sessions.BeginVoice(ctx, usecase.ChatInput{
		DeviceTypeID: id, SessionID: c.QueryParam("session_id"), Remember: c.QueryParam("remember") == "1",
	})
	if err != nil {
		writeASREvent(conn, asrSocketEvent{Type: streamEventError, Error: usecase.DescribeExecutionFailure(err, "", "turn")})
		return nil
	}
	serveVoiceTurn(ctx, cancel, conn, turn, format, h.voice.RecognizeLiveCaptureDetailed, h.voice.ReplyRuntime(h.chat), h.voice.StartTTSWarmup)
	return nil
}

func serveVoiceTurn(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, turn *usecase.ConversationTurn, format string, recognize func(context.Context, io.ReadCloser, string) (usecase.SpeechRecognition, error), reply func(context.Context, usecase.ChatInput, func(audio.Chunk) error) (usecase.ChatOutput, error), warmup func(context.Context, int64) func()) {
	input := &socketAudioReader{conn: conn, onEnd: func() {
		// Capture has reached EOF. The sole reader now watches for a close
		// or unexpected further messages during the reply.
		go func() {
			defer cancel()
			if _, _, err := conn.ReadMessage(); err != nil {
				log.Debug().Msg("browser voice peer disconnected")
			}
		}()
	}}
	write := func(frame trajectoryFrame) error {
		if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		return conn.WriteJSON(frame)
	}
	err := runTrajectoryFrames(ctx, write, func(ctx context.Context, emitAudio func(audio.Chunk) error, emitFrame func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		return turn.RunSpeech(ctx, usecase.SpeechTurn{
			Warmup: warmup,
			Recognize: func(ctx context.Context) (usecase.SpeechRecognition, error) {
				if err := emitFrame(trajectoryFrame{Type: streamEventReady}); err != nil {
					return usecase.SpeechRecognition{}, err
				}
				return recognize(ctx, input, format)
			},
			Recognized: func(result usecase.SpeechRecognition) error {
				return emitFrame(trajectoryFrame{Type: "stt", Text: result.Text})
			},
			Reply: func(ctx context.Context, in usecase.ChatInput) (usecase.ChatOutput, error) {
				return reply(ctx, in, emitAudio)
			},
			Deliver: deliver,
		})
	})
	if err != nil {
		log.Debug().Msg("browser voice delivery ended")
	}
}
