package usecase

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speechprotocol"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const maxDeviceSkillsPerReply = 8

// deviceSkillTurn is owned by the serialized model text sender. The plan is
// immutable; the transport supplies it only for an authenticated device.
type deviceSkillTurn struct {
	plan       DeviceSkillPlan
	decoder    speechprotocol.DeviceDecoder
	text       strings.Builder
	sink       func(string) error
	dispatched int
	rejected   int
}

func newDeviceSkillTurn(ctx context.Context, active domain.PublishedDeviceConfig) *deviceSkillTurn {
	resolve, ok := ctx.Value(deviceSkillResolverKey{}).(DeviceSkillResolver)
	if !ok || resolve == nil {
		return nil
	}
	return &deviceSkillTurn{plan: resolve(active)}
}

func (s *deviceSkillTurn) hasCommands() bool {
	return s != nil && len(s.plan.Skills) != 0 && s.plan.Dispatch != nil
}

func (s *deviceSkillTurn) count() int {
	if s == nil {
		return 0
	}
	return s.dispatched
}

func (s *deviceSkillTurn) actionOnly(reply string) bool {
	return s.count() > 0 && strings.TrimSpace(reply) == ""
}

func (s *deviceSkillTurn) instruction() string {
	if s == nil {
		return ""
	}
	if !s.hasCommands() {
		return "\n当前设备没有可执行的动作或表情 Skill。用户要求执行时，用自然口语说明无法执行，不输出动作标记、缩写或拟态指令。"
	}
	var b strings.Builder
	b.WriteString("\n设备 Skill 控制标记也是可朗读文本规则的许可例外，独立于语音演绎控制。它们不是 Tool 调用。只使用本轮明确提供的标记；不要生成底层方法、参数或伪指令。")
	b.WriteString("只要求动作或表情时，仅输出对应标记，不说确认台词。多个动作按要求顺序输出；动作与问答混合时，先输出需要立即执行的动作标记，再回答。")
	b.WriteString("只在确有依据时使用；不能执行的动作直接用自然口语说明。不要声称硬件已完成动作。不要把标记放入工具参数或复述的正文。字面 @ 写成 @@。每轮最多八个设备标记。\n本轮许可设备 Skill：\n")
	for _, skill := range s.plan.Skills {
		b.WriteString(fmt.Sprintf("@{%s} %q：%q\n", skill.Reference, skill.Name, skill.Description))
	}
	return b.String()
}

func (s *deviceSkillTurn) wrap(ctx context.Context, next func(string) error) func(string) error {
	if s == nil {
		return next
	}
	s.sink = next
	return func(delta string) error {
		parts, issues := s.decoder.Write(delta)
		s.rejected += len(issues)
		return s.consume(ctx, parts)
	}
}

func (s *deviceSkillTurn) consume(ctx context.Context, parts []speechprotocol.DeviceFragment) error {
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if part.Reference != "" {
			if err := s.dispatch(ctx, part.Reference); err != nil {
				return err
			}
			continue
		}
		s.text.WriteString(part.Text)
		if s.sink != nil {
			if err := s.sink(part.Text); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *deviceSkillTurn) dispatch(ctx context.Context, ref string) error {
	if !s.hasCommands() || s.dispatched >= maxDeviceSkillsPerReply {
		s.rejected++
		return nil
	}
	for _, skill := range s.plan.Skills {
		if skill.Reference == ref {
			stage := startExecutionStage(ctx, "device_skill", "Device Skill dispatch", ref)
			err := s.plan.Dispatch(ref)
			if err != nil {
				stage.finish("", err)
				return err
			}
			s.dispatched++
			stage.finish("sent", nil)
			return nil
		}
	}
	s.rejected++
	return nil
}

func (s *deviceSkillTurn) finish(ctx context.Context, reply string) (string, error) {
	if s == nil {
		return reply, nil
	}
	parts, issues := s.decoder.Finish()
	s.rejected += len(issues)
	if err := s.consume(ctx, parts); err != nil {
		return "", err
	}
	if s.rejected > 0 {
		log.Warn().Int("rejected_controls", s.rejected).Msg("device skill protocol recovered")
	}
	return s.text.String(), nil
}

func finishDeviceChat(ctx context.Context, skills *deviceSkillTurn, reply string) (string, error) {
	reply, err := skills.finish(ctx, reply)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(reply) == "" && !skills.actionOnly(reply) {
		return "", apperr.New(apperr.ErrInternalServer, "Demo model returned an empty answer")
	}
	return reply, nil
}
