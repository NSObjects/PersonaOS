package agentdemohttp

import (
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

// ListMemoryEntries returns the authenticated operator's published entries.
func (h *Handler) ListMemoryEntries(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "device type")
	if err != nil {
		return err
	}
	after, err := httpreq.QueryInt64(c, "after_id", 0)
	if err != nil {
		return err
	}
	page, err := h.chat.ListMemoryEntries(c.Request().Context(), id, after)
	if err != nil {
		return err
	}
	return httpresp.OK(c, page)
}
