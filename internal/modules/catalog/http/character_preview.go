package cataloghttp

import (
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpreq"
	"github.com/NSObjects/PersonaOS/internal/platform/server/httpresp"
)

// PreviewCharacter renders only caller-supplied data; it neither reads nor writes a character.
func (h *Handler) PreviewCharacter(c *echo.Context) error {
	var in struct {
		usecase.CharacterInput
		SampleMessage string `json:"sample_message,omitempty"`
	}
	if err := httpreq.BindAndValidate(c, &in); err != nil {
		return err
	}
	preview, err := usecase.PreviewCharacterForMessage(in.CharacterInput, in.SampleMessage)
	if err != nil {
		return err
	}
	return httpresp.OK(c, preview)
}
