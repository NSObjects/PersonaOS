package xiaozhi

import (
	"errors"
	"slices"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	skillMessage    = "skill"
	maxDeviceSkills = 128
	maxTurnSkills   = 8
)

// ErrInvalidSkill indicates an unavailable reference or exhausted turn budget.
var ErrInvalidSkill = errors.New("invalid device skill")

// SkillStatus is the device-reported result, not a transport write result.
type SkillStatus string

// Supported acknowledgement states; a terminal result cannot be overwritten.
const (
	SkillReceived SkillStatus = "received"
	SkillExecuted SkillStatus = "executed"
	SkillRejected SkillStatus = "rejected"
)

func validDeviceSkills(references []string) bool {
	if len(references) > maxDeviceSkills {
		return false
	}
	seen := make(map[string]bool, len(references))
	for _, reference := range references {
		if !catalog.ValidDeviceSkillReference(reference) || seen[reference] {
			return false
		}
		seen[reference] = true
	}
	return true
}

// SkillCommand is an opaque, parameter-free, turn-scoped execution message.
type SkillCommand struct {
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	State     string `json:"state"`
	Turn      uint64 `json:"turn"`
	CommandID uint32 `json:"command_id"`
	Reference string `json:"reference"`
}

// SkillAck is parsed only after the connection session ID has been validated.
type SkillAck struct {
	Turn      uint64
	CommandID uint32
	Status    SkillStatus
}

func (a SkillAck) valid() bool {
	return a.Turn > 0 && a.CommandID > 0 && a.CommandID <= maxTurnSkills &&
		(a.Status == SkillReceived || a.Status == SkillExecuted || a.Status == SkillRejected)
}

// EmitSkill uses the same generation fence as audio. authorized must be the
// intersection of the current applied config and the connected device's capabilities.
// The bounded write callback must not reenter Turns.
func (s *Turns) EmitSkill(turn *Turn, sessionID, reference string, authorized []string, write func(SkillCommand) error) error {
	if sessionID == "" || !catalog.ValidDeviceSkillReference(reference) || !slices.Contains(authorized, reference) || write == nil {
		return ErrInvalidSkill
	}
	return s.Emit(turn, func() error {
		if turn.skillCount >= maxTurnSkills {
			return ErrInvalidSkill
		}
		command := SkillCommand{
			SessionID: sessionID, Type: skillMessage, State: "execute",
			Turn: turn.Number(), CommandID: turn.skillCount + 1, Reference: reference,
		}
		if err := write(command); err != nil {
			return err
		}
		turn.skillCount++
		return nil
	})
}

// AcknowledgeSkill accepts only forward status transitions for a sent command
// on the active generation. No ACK can release a turn or commit its history.
func (s *Turns) AcknowledgeSkill(ack SkillAck) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	turn := s.active
	if !ack.valid() || turn == nil || turn.ctx.Err() != nil || turn.number != ack.Turn || ack.CommandID > turn.skillCount {
		return false
	}
	status := &turn.skills[ack.CommandID-1]
	if *status == SkillExecuted || *status == SkillRejected || *status == ack.Status {
		return false
	}
	*status = ack.Status
	return true
}
