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
	deferDevice  bool
}

func readAssistantMessage(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error, correcting bool) (string, error) {
	reply, _, err := readAssistantMessageStatus(ctx, output, emit, correcting)
	return reply, err
}

func readAssistantMessageStatus(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], emit func(string) error, correcting bool) (string, bool, error) {
	if output.IsStreaming {
		return readAgentStreamStatus(ctx, output, emit, correcting)
	}
	// readAgentReply already suppresses a non-streaming tool-call message.
	reply, err := readAgentReply(ctx, output, emit)
	return reply, false, err
}

func (o *controlReplyOutput) read(ctx context.Context, output *adk.TypedMessageVariant[*schema.AgenticMessage], observe func(string) error, correcting bool) (string, error) {
	var decoder control.Decoder
	var plain strings.Builder
	var rejected, syntax int
	gate := deviceCommitGate{enabled: o.deferDevice}
	deliver := func(event control.Event) error {
		return o.deliver(ctx, event, &plain, observe)
	}
	consume := func(events []control.Event, issues []control.Issue) error {
		syntax += len(issues)
		for _, event := range events {
			if event.Kind != control.Text && !o.capabilities.Allows(event) {
				rejected++
				// On hardware, a final unapproved device command must not
				// be silently dropped before dependent speech. Intermediate
				// tool-call suffixes still go through the same commit gate.
				if !IsDeviceReply(ctx) || !isDeviceControl(event) {
					continue
				}
			}
			if err := gate.write(ctx, event, deliver); err != nil {
				return err
			}
		}
		return nil
	}
	_, toolCalling, err := readAssistantMessageStatus(ctx, output, func(delta string) error {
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
	if err := gate.finish(ctx, toolCalling, deliver); err != nil {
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

// deliver validates deferred hardware commands at commit time, before their
// dependent text reaches the preview or TTS. Ordinary web output still
// strips unsupported markers without executing hardware.
func (o *controlReplyOutput) deliver(ctx context.Context, event control.Event, plain *strings.Builder, observe func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if isDeviceControl(event) && !o.capabilities.Allows(event) {
		err := apperr.NewBadRequest("unapproved device control")
		startControlDecision(ctx, event.Kind, "")(DeviceControlUnauthorized, err)
		return err
	}
	if event.Kind == control.Text {
		plain.WriteString(event.Value)
		if observe != nil {
			if err := observe(event.Value); err != nil {
				return err
			}
		}
	}
	return o.emit(event)
}
