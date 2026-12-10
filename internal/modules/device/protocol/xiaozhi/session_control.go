package xiaozhi

import (
	"encoding/json"
	"time"
)

// Device Session V2 is an optional capability of wire version 1.
const (
	SessionHeartbeatInterval = 30 * time.Second
	SessionHeartbeatTimeout  = 3 * SessionHeartbeatInterval
	SessionIDLimit           = 128
	VisionReasonLimit        = 256
)

// Device Session V2 message types and states.
const (
	SessionHeartbeat    = "heartbeat"
	SessionConversation = "conversation"
	SessionVision       = "vision"
	SessionStart        = "start"
	SessionEnd          = "end"
	SessionStarted      = "started"
	SessionEnded        = "ended"
	SessionEndRequested = "end_requested"
	SessionAck          = "ack"
	VisionConfigState   = "config"
	VisionRunning       = "running"
	VisionStopped       = "stopped"
	VisionError         = "error"
)

// Server-initiated conversation end reasons are stable wire values.
const (
	ConversationReasonIdle        = "idle"
	ConversationReasonRecognition = "recognition_failed"
	ConversationReasonBusy        = "busy"
)

// SessionControl represents a V2 control or its acknowledgement. It is
// separate from legacy listen/abort messages and uses the same session fence.
type SessionControl struct {
	Type           string `json:"type"`
	State          string `json:"state,omitempty"`
	SessionID      string `json:"session_id"`
	Seq            uint64 `json:"seq,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	Revision       uint64 `json:"revision,omitempty"`
	Status         string `json:"status,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// VisionConfigMessage is the complete desired configuration sent by the server.
// URL derivation, authorization and revision ordering belong to the vision runtime.
type VisionConfigMessage struct {
	Type       string `json:"type"`
	State      string `json:"state"`
	SessionID  string `json:"session_id"`
	Revision   uint64 `json:"revision"`
	Enabled    bool   `json:"enabled"`
	IntervalMS int    `json:"interval_ms"`
	UploadURL  string `json:"upload_url"`
}

// ParseSessionControl validates device-to-server V2 messages. Callers must
// first require negotiated capabilities and then enforce state and sequence.
func ParseSessionControl(data []byte, sessionID string) (SessionControl, error) {
	var msg SessionControl
	if sessionID == "" || len(data) == 0 || len(data) > MaxHelloBytes ||
		json.Unmarshal(data, &msg) != nil || msg.SessionID != sessionID {
		return SessionControl{}, ErrInvalidControl
	}
	if !validSessionControl(msg) {
		return SessionControl{}, ErrInvalidControl
	}
	return msg, nil
}

func validSessionControl(msg SessionControl) bool {
	switch msg.Type {
	case SessionHeartbeat:
		return validHeartbeatControl(msg)
	case SessionConversation:
		return validConversationControl(msg)
	case SessionVision:
		return validVisionAck(msg)
	default:
		return false
	}
}

func validHeartbeatControl(msg SessionControl) bool {
	return msg.State == "" && msg.Seq > 0 && msg.RequestID == "" &&
		msg.ConversationID == "" && msg.Revision == 0 && msg.Status == "" && msg.Reason == ""
}

func validConversationControl(msg SessionControl) bool {
	if !validSessionIdentifier(msg.RequestID) || msg.Seq != 0 || msg.Revision != 0 ||
		msg.Status != "" || msg.Reason != "" {
		return false
	}
	switch msg.State {
	case SessionStart:
		return msg.ConversationID == ""
	case SessionEnd:
		return validSessionIdentifier(msg.ConversationID)
	default:
		return false
	}
}

func validVisionAck(msg SessionControl) bool {
	return msg.State == SessionAck && msg.Revision > 0 && msg.Seq == 0 &&
		msg.RequestID == "" && msg.ConversationID == "" &&
		len(msg.Reason) <= VisionReasonLimit &&
		(msg.Status == VisionRunning || msg.Status == VisionStopped || msg.Status == VisionError)
}

func validSessionIdentifier(value string) bool {
	if len(value) == 0 || len(value) > SessionIDLimit {
		return false
	}
	for _, c := range value {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			continue
		default:
			return false
		}
	}
	return true
}
