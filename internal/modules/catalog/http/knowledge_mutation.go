package cataloghttp

import (
	"strconv"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

type knowledgeMutationInput struct {
	ExpectedVersion string `json:"expected_version"`
	Filename        string `json:"filename"`
	Text            string `json:"text"`
}

// ReplaceKnowledgeSource updates a source without changing its stable ID.
func (h *ResourceHandler) ReplaceKnowledgeSource(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "capability resource")
	if err != nil {
		return err
	}
	if isKnowledgeMultipart(c.Request()) {
		filename, data, readErr := readKnowledgePDF(c.Request())
		if readErr != nil {
			return readErr
		}
		value, replaceErr := h.uc.ReplaceKnowledgePDF(c.Request().Context(), id, c.Param("sourceId"), c.QueryParam("expected_version"), filename, data)
		return h.sourceMutationResponse(c, id, "updated knowledge source", value, replaceErr)
	}
	var in knowledgeMutationInput
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	value, err := h.uc.ReplaceKnowledgeSource(c.Request().Context(), id, c.Param("sourceId"), in.ExpectedVersion, in.Filename, in.Text)
	return h.sourceMutationResponse(c, id, "updated knowledge source", value, err)
}

// RemoveKnowledgeSource removes membership from the current version.
func (h *ResourceHandler) RemoveKnowledgeSource(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "capability resource")
	if err != nil {
		return err
	}
	value, err := h.uc.RemoveKnowledgeSource(c.Request().Context(), id, c.Param("sourceId"), c.QueryParam("expected_version"))
	return h.sourceMutationResponse(c, id, "removed knowledge source", value, err)
}

// ReindexKnowledgeSource rebuilds one source using its archived input.
func (h *ResourceHandler) ReindexKnowledgeSource(c *echo.Context) error {
	id, err := httpreq.PathID(c, "id", "capability resource")
	if err != nil {
		return err
	}
	var in knowledgeMutationInput
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	value, err := h.uc.ReindexKnowledgeSource(c.Request().Context(), id, c.Param("sourceId"), in.ExpectedVersion)
	return h.sourceMutationResponse(c, id, "reindexed knowledge source", value, err)
}

func (h *ResourceHandler) sourceMutationResponse(c *echo.Context, id int64, action string, value domain.Resource, err error) error {
	err = h.audit.Record(c, "update", "capability_resource", strconv.FormatInt(id, 10), action, err)
	if err != nil {
		return err
	}
	return httpresp.OK(c, value)
}
