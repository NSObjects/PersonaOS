package xiaozhi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	skillTestSession = "skill-session"
	skillTestRef     = "expression:happy"
)

func TestHelloDeviceSkills(t *testing.T) {
	hello, err := ParseHello([]byte(firmwareHello))
	if err != nil || len(hello.DeviceSkills) != 0 {
		t.Fatalf("legacy hello: %+v %v", hello, err)
	}
	hello.DeviceSkills = []string{skillTestRef, "action:221"}
	data, err := json.Marshal(hello)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseHello(data)
	if err != nil || !slices.Equal(got.DeviceSkills, hello.DeviceSkills) {
		t.Fatalf("capabilities: %+v %v", got, err)
	}
	for _, refs := range [][]string{{skillTestRef, skillTestRef}, {"system:reboot"}, {""}, make([]string, maxDeviceSkills+1)} {
		hello.DeviceSkills = refs
		data, err := json.Marshal(hello)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseHello(data); !errors.Is(err, ErrInvalidHello) {
			t.Fatalf("accepted invalid capabilities: %v", refs)
		}
	}
}

func TestSkillAckControl(t *testing.T) {
	const raw = `{"session_id":"skill-session","type":"skill","state":"executed","turn":2,"command_id":1}`
	got, err := ParseControl([]byte(raw), skillTestSession)
	if err != nil || got.Action != SkillAcknowledged || got.Ack != (SkillAck{Turn: 2, CommandID: 1, Status: SkillExecuted}) {
		t.Fatalf("ack = %+v, %v", got, err)
	}
	for _, data := range []string{
		strings.Replace(raw, skillTestSession, "other", 1),
		strings.Replace(raw, "executed", "execute", 1),
		strings.Replace(raw, `"turn":2`, `"turn":0`, 1),
		strings.Replace(raw, `"command_id":1`, `"command_id":9`, 1),
	} {
		if _, err := ParseControl([]byte(data), skillTestSession); !errors.Is(err, ErrInvalidControl) {
			t.Fatalf("accepted invalid ack: %s", data)
		}
	}
}

func TestSkillGenerationAndAck(t *testing.T) {
	var turns Turns
	t.Cleanup(turns.Close)
	turn, err := turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	authorized := []string{skillTestRef}
	var command SkillCommand
	write := func(msg SkillCommand) error { command = msg; return nil }
	if err := turns.EmitSkill(turn, skillTestSession, skillTestRef, nil, write); !errors.Is(err, ErrInvalidSkill) {
		t.Fatalf("unauthorized write: %v", err)
	}
	if err := turns.EmitSkill(turn, skillTestSession, skillTestRef, authorized, write); err != nil {
		t.Fatal(err)
	}
	if command.Turn != turn.Number() || command.CommandID != 1 || command.Reference != skillTestRef || command.SessionID != skillTestSession {
		t.Fatalf("command = %+v", command)
	}
	ack := SkillAck{Turn: turn.Number(), CommandID: 1, Status: SkillReceived}
	if !turns.AcknowledgeSkill(ack) || turns.AcknowledgeSkill(ack) {
		t.Fatal("received acknowledgement was not idempotent")
	}
	ack.Status = SkillExecuted
	if !turns.AcknowledgeSkill(ack) || turns.AcknowledgeSkill(ack) {
		t.Fatal("terminal acknowledgement was not idempotent")
	}
	ack.Status = SkillRejected
	if turns.AcknowledgeSkill(ack) {
		t.Fatal("terminal result overwritten")
	}
	turns.Abort()
	if _, err := turns.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	if turns.AcknowledgeSkill(ack) || !errors.Is(turns.EmitSkill(turn, skillTestSession, skillTestRef, authorized, write), context.Canceled) {
		t.Fatal("stale turn accepted")
	}
}

func TestSkillBudgetAndFailedWrite(t *testing.T) {
	var turns Turns
	t.Cleanup(turns.Close)
	turn, err := turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	authorized := []string{skillTestRef}
	failed := errors.New("write failed")
	if err := turns.EmitSkill(turn, skillTestSession, skillTestRef, authorized, func(SkillCommand) error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("failed write: %v", err)
	}
	ack := SkillAck{Turn: turn.Number(), CommandID: 1, Status: SkillExecuted}
	if turns.AcknowledgeSkill(ack) {
		t.Fatal("ack for failed write accepted")
	}
	for i := uint32(1); i <= maxTurnSkills; i++ {
		if err := turns.EmitSkill(turn, skillTestSession, skillTestRef, authorized, func(msg SkillCommand) error {
			if msg.CommandID != i {
				t.Fatalf("command ID %d, want %d", msg.CommandID, i)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := turns.EmitSkill(turn, skillTestSession, skillTestRef, authorized, func(SkillCommand) error { return nil }); !errors.Is(err, ErrInvalidSkill) {
		t.Fatalf("turn budget exceeded: %v", err)
	}
}
