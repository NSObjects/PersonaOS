package agentdemohttp

import (
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

// DeleteMemoryEntry applies an explicitly reviewed deletion of one entry.
func (h *Handler) DeleteMemoryEntry(c *echo.Context) error {
	deviceID, err := httpreq.PathID(c, "id", "device type")
	if err != nil {
		return err
	}
	entryID, err := httpreq.PathID(c, "entry_id", "memory entry")
	if err != nil {
		return err
	}
	var in usecase.ReviewedMemoryDeletion
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	if err := h.chat.DeleteMemoryEntry(c.Request().Context(), deviceID, entryID, in); err != nil {
		return err
	}
	return httpresp.OK(c, nil)
}
