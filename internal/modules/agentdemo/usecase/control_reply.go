package usecase

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// controlReplyOutput belongs to the serialized model output of one turn.
// Its immutable capability selection is also the source of the model prompt.
// Decoder state, in contrast, belongs to a single assistant message.
type controlReplyOutput struct {
	capabilities control.Capabilities
	emit         func(control.Event) error
	finish       func() error
	bytes        int
}

func readAssistantMessage(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error, correcting bool) (string, error) {
	if correcting && output.IsStreaming {
		return readAgentStream(ctx, output, emit, true)
	}
	return readAgentReply(ctx, output, emit)
}

func (o *controlReplyOutput) read(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], observe func(string) error, correcting bool) (string, error) {
	var decoder control.Decoder
	var plain strings.Builder
	var rejected, syntax int
	consume := func(events []control.Event, issues []control.Issue) error {
		syntax += len(issues)
		for _, event := range events {
			if err := ctx.Err(); err != nil {
				return err
			}
			if event.Kind == control.Text {
				plain.WriteString(event.Value)
				if observe != nil {
					if err := observe(event.Value); err != nil {
						return err
					}
				}
			} else if !o.capabilities.Allows(event) {
				rejected++
				continue
			}
			if err := o.emit(event); err != nil {
				return err
			}
		}
		return nil
	}
	_, err := readAssistantMessage(ctx, output, func(delta string) error {
		if !IsDeviceReply(ctx) {
			o.bytes += len(delta)
			if o.bytes > maxVoiceText {
				return apperr.NewBadRequest("voice reply is too long")
			}
		}
		return consume(decoder.Write(delta))
	}, correcting)
	if err != nil {
		return "", err
	}
	if err := consume(decoder.Finish()); err != nil {
		return "", err
	}
	if syntax+rejected > 0 {
		log.Warn().Int("syntax_issues", syntax).Int("unauthorized", rejected).Msg("character control recovered")
	}
	if err := o.finish(); err != nil {
		return "", err
	}
	return plain.String(), nil
}
