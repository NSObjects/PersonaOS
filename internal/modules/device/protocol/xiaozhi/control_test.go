package xiaozhi

import "testing"

func TestFirmwareControl(t *testing.T) {
	const sid = "firmware-session"
	for _, tc := range []struct {
		data string
		want Control
	}{
		{data: `{"session_id":"firmware-session","type":"listen","state":"start","mode":"auto"}`, want: Control{Action: ListenStart, Mode: ModeAuto}},
		{data: `{"session_id":"firmware-session","type":"listen","state":"start","mode":"manual"}`, want: Control{Action: ListenStart, Mode: ModeManual}},
		{data: `{"session_id":"firmware-session","type":"listen","state":"start","mode":"realtime"}`, want: Control{Action: ListenStart, Mode: ModeRealtime}},
		{data: `{"session_id":"firmware-session","type":"listen","state":"stop"}`, want: Control{Action: ListenStop}},
		{data: `{"session_id":"firmware-session","type":"listen","state":"detect","text":"hello"}`, want: Control{Action: ListenDetect, Text: "hello"}},
		{data: `{"session_id":"firmware-session","type":"abort","reason":"wake_word_detected"}`, want: Control{Action: Abort, Reason: "wake_word_detected"}},
		{data: `{"session_id":"firmware-session","type":"abort"}`, want: Control{Action: Abort}},
	} {
		got, err := ParseControl([]byte(tc.data), sid)
		if err != nil || got != tc.want {
			t.Fatalf("control %s: %+v, %v", tc.data, got, err)
		}
	}
	for _, data := range []string{
		`{"session_id":"other","type":"abort"}`,
		`{"type":"listen","state":"stop"}`,
		`{"session_id":"firmware-session","type":"listen","state":"start","mode":"unknown"}`,
		`{"session_id":"firmware-session","type":"listen","state":"unknown"}`,
		`{"session_id":"firmware-session","type":"mcp"}`,
		`{"session_id":"firmware-session","type":"abort"}{}`,
	} {
		if _, err := ParseControl([]byte(data), sid); err == nil {
			t.Fatalf("accepted invalid control: %s", data)
		}
	}
}
