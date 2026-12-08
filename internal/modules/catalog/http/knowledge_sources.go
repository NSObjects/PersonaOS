package cataloghttp

import (
	"strconv"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

// KnowledgeSources lists source membership for the current knowledge version.
func (h *ResourceHandler) KnowledgeSources(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "capability resource")
	if err != nil {
		return err
	}
	result, err := h.uc.ListKnowledgeSources(c.Request().Context(), id)
	if err != nil {
		return err
	}
	return httpresp.OK(c, result)
}

// AppendKnowledgeSource imports one independent source using the existing
// text ingestion limits. The server controls all revision identifiers.
func (h *ResourceHandler) AppendKnowledgeSource(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "capability resource")
	if err != nil {
		return err
	}
	if isKnowledgeMultipart(c.Request()) {
		filename, data, readErr := readKnowledgePDF(c.Request())
		if readErr != nil {
			return readErr
		}
		value, appendErr := h.uc.AppendKnowledgePDF(c.Request().Context(), id, filename, data)
		return h.sourceMutationResponse(c, id, "appended knowledge source", value, appendErr)
	}
	var in struct {
		Filename string `json:"filename"`
		Text     string `json:"text"`
	}
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	value, err := h.uc.AppendKnowledgeSource(c.Request().Context(), id, in.Filename, in.Text)
	err = h.audit.Record(c, "update", "capability_resource", strconv.FormatInt(id, 10), "appended knowledge source", err)
	if err != nil {
		return err
	}
	return httpresp.OK(c, value)
}
