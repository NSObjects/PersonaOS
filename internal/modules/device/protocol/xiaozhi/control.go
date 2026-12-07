package xiaozhi

import (
	"encoding/json"
	"errors"
)

// Action identifies the supported device-to-server control messages.
type Action uint8

// Supported control actions from the pinned firmware.
const (
	ListenStart Action = iota + 1
	ListenStop
	ListenDetect
	Abort
	SkillAcknowledged
)

// ListeningMode is the firmware's listen/start mode.
type ListeningMode string

// Firmware listening modes; recognizing realtime does not imply AEC support.
const (
	ModeAuto     ListeningMode = "auto"
	ModeManual   ListeningMode = "manual"
	ModeRealtime ListeningMode = "realtime"
)

// ErrInvalidControl indicates malformed, unsupported or cross-session control.
var ErrInvalidControl = errors.New("invalid device control message")

// Control is a validated command scoped to its connection's server-issued ID.
type Control struct {
	Action Action
	Mode   ListeningMode
	Text   string
	Reason string
	Ack    SkillAck
}

type wireControl struct {
	SessionID string        `json:"session_id"`
	Type      string        `json:"type"`
	State     string        `json:"state"`
	Mode      ListeningMode `json:"mode"`
	Text      string        `json:"text"`
	Reason    string        `json:"reason"`
	Turn      uint64        `json:"turn"`
	CommandID uint32        `json:"command_id"`
}

// ParseControl validates a firmware text message after hello negotiation.
func ParseControl(data []byte, sessionID string) (Control, error) {
	var msg wireControl
	if sessionID == "" || len(data) == 0 || len(data) > MaxHelloBytes ||
		json.Unmarshal(data, &msg) != nil || msg.SessionID != sessionID {
		return Control{}, ErrInvalidControl
	}
	switch msg.Type {
	case "abort":
		if len(msg.Reason) > 128 {
			return Control{}, ErrInvalidControl
		}
		return Control{Action: Abort, Reason: msg.Reason}, nil
	case "listen":
		return parseListen(msg)
	case skillMessage:
		ack := SkillAck{Turn: msg.Turn, CommandID: msg.CommandID, Status: SkillStatus(msg.State)}
		if !ack.valid() {
			return Control{}, ErrInvalidControl
		}
		return Control{Action: SkillAcknowledged, Ack: ack}, nil
	default:
		return Control{}, ErrInvalidControl
	}
}

func parseListen(msg wireControl) (Control, error) {
	switch msg.State {
	case "start":
		switch msg.Mode {
		case ModeAuto, ModeManual, ModeRealtime:
			return Control{Action: ListenStart, Mode: msg.Mode}, nil
		}
	case "stop":
		return Control{Action: ListenStop}, nil
	case "detect":
		if len(msg.Text) <= 512 {
			return Control{Action: ListenDetect, Text: msg.Text}, nil
		}
	}
	return Control{}, ErrInvalidControl
}
