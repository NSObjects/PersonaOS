package devicehttp

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	device "github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
)

type mcpDirectory struct {
	tools map[string]xiaozhi.MCPTool
}

// Resolve from the Agent's exact applied snapshot. The read-only directory
// is published only after complete discovery; an unfinished discovery does
// not delay the turn. No display capability is inferred from MCP.
func (s *deviceCaptureSession) skillResolver(turn *xiaozhi.Turn) agent.DeviceSkillResolver {
	return func(active catalog.PublishedDeviceConfig) agent.DeviceSkillPlan {
		directory := s.mcpDirectory.Load()
		if directory == nil || active.DeviceType.ID != s.deviceTypeID || active.Version <= 0 || !s.turns.IsActive(turn) || !s.canOfferAction(turn) {
			return agent.DeviceSkillPlan{}
		}
		bindings := device.ResolveDeviceSkillBindings(active, directory.tools, nil)
		skills := make([]agent.DeviceSkill, 0, len(bindings))
		for ref, binding := range bindings {
			skills = append(skills, agent.DeviceSkill{Reference: ref, Name: binding.Resource.Name, Description: binding.Resource.Description})
		}
		if len(skills) == 0 {
			return agent.DeviceSkillPlan{}
		}
		slices.SortFunc(skills, func(a, b agent.DeviceSkill) int { return strings.Compare(a.Reference, b.Reference) })
		return agent.DeviceSkillPlan{
			Skills:      skills,
			MaxControls: 1,
			Dispatch: func(ref string) error {
				binding, ok := bindings[ref]
				if !ok {
					return xiaozhi.ErrMCPActionUnavailable
				}
				return s.dispatchAction(turn, ref, binding)
			},
		}
	}
}

func (s *deviceCaptureSession) canOfferAction(turn *xiaozhi.Turn) bool {
	s.actionMu.Lock()
	defer s.actionMu.Unlock()
	return s.actionWindow.allows(turn.Number(), time.Now())
}

func (s *deviceCaptureSession) dispatchAction(turn *xiaozhi.Turn, ref string, binding device.DeviceSkillBinding) error {
	s.actionMu.Lock()
	defer s.actionMu.Unlock()
	if !s.turns.IsActive(turn) {
		return context.Canceled
	}
	now := time.Now()
	if !s.actionWindow.allows(turn.Number(), now) {
		return xiaozhi.ErrMCPActionUnavailable
	}
	s.expireActions(now)
	receipt, err := s.mcpActions.Dispatch(&s.turns, turn, s.sessionID, ref, binding.Tool, binding.Arguments, now, s.writeMCP)
	if receipt.ID != 0 {
		s.actionWindow.record(turn.Number(), time.Now())
		s.logActionReceipt(receipt)
	}
	return err
}

func (s *deviceCaptureSession) expireActions(now time.Time) {
	for _, receipt := range s.mcpActions.Expire(now) {
		s.logActionReceipt(receipt)
	}
}

func (s *deviceCaptureSession) closeActions() {
	for _, receipt := range s.mcpActions.Drain() {
		s.logActionReceipt(receipt)
	}
}

func (s *deviceCaptureSession) logActionReceipt(receipt xiaozhi.MCPActionReceipt) {
	if s.traces != nil {
		s.traces.recordAction(s.deviceID, s.sessionID, receipt, time.Now())
	}
	log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
		Uint64("turn", receipt.Turn).Uint32("rpc_id", receipt.ID).
		Str("skill", receipt.Reference).Str("status", string(receipt.Status)).Msg("device skill action")
}

func (s *deviceCaptureSession) recentDeviceActions(turn *xiaozhi.Turn) []agent.DeviceActionFact {
	s.expireActions(time.Now())
	receipts := s.mcpActions.RecentBefore(turn.Number())
	facts := make([]agent.DeviceActionFact, 0, len(receipts))
	for _, receipt := range receipts {
		facts = append(facts, agent.DeviceActionFact{
			Turn: receipt.Turn, Reference: receipt.Reference, Status: string(receipt.Status),
		})
	}
	return facts
}
