package agentdemohttp

import (
	"context"

	"github.com/NSObjects/go-speech/audio"
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
)

// IdleFollowUp requests one explicitly enabled text-only proactive turn.
func (h *Handler) IdleFollowUp(c *echo.Context) error {
	var in usecase.IdleFollowUpRequest
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	idle, err := h.chat.PrepareIdleFollowUp(c.Request().Context(), h.sessions, c.Param("id"), in)
	if err != nil {
		return err
	}
	return writeDeliveredTrajectory(c.Request().Context(), c.Response(), func(ctx context.Context, _ func(audio.Chunk) error, _ func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		return idle.Run(ctx, deliver)
	})
}
