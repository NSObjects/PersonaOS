package xiaozhi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSessionHelloCapabilities(t *testing.T) {
	raw := strings.Replace(firmwareHello, `"mcp":true`,
		`"mcp":true,"device_session_v2":true,"vision_jpeg":true`, 1)
	hello, err := ParseHello([]byte(raw))
	if err != nil || hello.Features == nil || !hello.Features.MCP ||
		!hello.Features.DeviceSessionV2 || !hello.Features.VisionJPEG {
		t.Fatalf("hello = %+v, %v", hello, err)
	}
	legacy, err := ParseHello([]byte(firmwareHello))
	if err != nil || legacy.Features == nil || legacy.Features.DeviceSessionV2 || legacy.Features.VisionJPEG {
		t.Fatalf("legacy hello = %+v, %v", legacy, err)
	}
	reply, err := ServerHello("server-session", PlaybackRate, PlaybackFrameDuration)
	if err != nil || reply.Features != nil {
		t.Fatalf("server advertised unimplemented capability: %+v, %v", reply, err)
	}
}

func TestParseSessionControl(t *testing.T) {
	const sid = "session-a"
	for _, tc := range []struct {
		name string
		msg  SessionControl
	}{
		{name: "heartbeat", msg: SessionControl{Type: SessionHeartbeat, SessionID: sid, Seq: 1}},
		{name: "start", msg: SessionControl{Type: SessionConversation, State: SessionStart, SessionID: sid, RequestID: "req-1"}},
		{name: "end", msg: SessionControl{Type: SessionConversation, State: SessionEnd, SessionID: sid, RequestID: "req-2", ConversationID: "conv-1"}},
		{name: "running", msg: SessionControl{Type: SessionVision, State: SessionAck, SessionID: sid, Revision: 12, Status: VisionRunning}},
		{name: "stopped", msg: SessionControl{Type: SessionVision, State: SessionAck, SessionID: sid, Revision: 13, Status: VisionStopped}},
		{name: "error", msg: SessionControl{Type: SessionVision, State: SessionAck, SessionID: sid, Revision: 14, Status: VisionError, Reason: "camera"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.msg)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseSessionControl(raw, sid)
			if err != nil || got != tc.msg {
				t.Fatalf("control = %+v, %v, want %+v", got, err, tc.msg)
			}
			if _, err := ParseControl(raw, sid); err == nil {
				t.Fatal("legacy parser accepted V2 message")
			}
			if _, err := ParseSessionControl(raw, "other"); err == nil {
				t.Fatal("accepted foreign session")
			}
		})
	}
}

func TestSessionControlRejectsInvalidMessages(t *testing.T) {
	const sid = "session-a"
	for _, raw := range []string{
		`{"type":"heartbeat","session_id":"session-a"}`,
		`{"type":"heartbeat","session_id":"session-a","seq":-1}`,
		`{"type":"heartbeat","session_id":"session-a","seq":1.5}`,
		`{"type":"heartbeat","session_id":"session-a","state":"ack","seq":1}`,
		`{"type":"conversation","state":"start","session_id":"session-a"}`,
		`{"type":"conversation","state":"start","session_id":"session-a","request_id":"a","conversation_id":"old"}`,
		`{"type":"conversation","state":"start","session_id":"session-a","request_id":"bad id"}`,
		`{"type":"conversation","state":"start","session_id":"session-a","request_id":"` + strings.Repeat("a", SessionIDLimit+1) + `"}`,
		`{"type":"conversation","state":"end","session_id":"session-a","request_id":"a"}`,
		`{"type":"conversation","state":"ended","session_id":"session-a","request_id":"a","conversation_id":"b"}`,
		`{"type":"vision","state":"ack","session_id":"session-a","revision":0,"status":"running"}`,
		`{"type":"vision","state":"ack","session_id":"session-a","revision":1,"status":"config"}`,
		`{"type":"vision","state":"ack","session_id":"session-a","revision":1,"status":"error","reason":"` + strings.Repeat("a", VisionReasonLimit+1) + `"}`,
		`{"type":"vision","state":"config","session_id":"session-a","revision":1,"enabled":true}`,
		`{"type":"listen","state":"start","session_id":"session-a","mode":"auto"}`,
		`{"type":"heartbeat","session_id":"session-a","seq":1}{}`,
		strings.Repeat(" ", MaxHelloBytes+1),
	} {
		if _, err := ParseSessionControl([]byte(raw), sid); err == nil {
			t.Fatalf("accepted invalid V2 message: %s", raw)
		}
	}
}
