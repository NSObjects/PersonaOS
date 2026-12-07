package devicehttp

import (
	"testing"

	"github.com/gorilla/websocket"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestDeviceSkillNegotiationPreservesVoiceAndIgnoresUnmatchedAck(t *testing.T) {
	conn := captureTestConn(t, simulateRecognition)
	sid := readFirmwareHelloWithSkills(t, conn, []string{"expression:happy", "action:221"})
	ack := struct {
		SessionID string `json:"session_id"`
		Type      string `json:"type"`
		State     string `json:"state"`
		Turn      uint64 `json:"turn"`
		CommandID uint32 `json:"command_id"`
	}{
		SessionID: sid, Type: "skill", State: "executed", Turn: 1, CommandID: 1,
	}
	// No command has been dispatched; neither an unsolicited ACK nor a stale
	// one may stop recognition or affect a subsequent turn.
	for range 2 {
		sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
		if err := conn.WriteJSON(ack); err != nil {
			t.Fatal(err)
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
			t.Fatal(err)
		}
		sendCaptureControl(t, conn, sid, deviceStopState, "")
		var reply deviceEvent
		if err := conn.ReadJSON(&reply); err != nil {
			t.Fatal(err)
		}
		if reply.SessionID != sid || reply.Type != sttMessage || reply.Text != simulatedTranscript {
			t.Fatalf("unexpected recognition message: %+v", reply)
		}
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	}
}
