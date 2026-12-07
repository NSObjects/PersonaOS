package devicehttp

import (
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const maxDeviceTraceEvents = 256

// deviceTurnTrace collects the same execution events used by the web demo,
// without persisting conversation text, tool arguments or raw audio to logs.
type deviceTurnTrace struct {
	mu           sync.Mutex
	start        time.Time
	sessionID    string
	deviceID     int64
	deviceTypeID int64
	number       uint64
	mode         xiaozhi.ListeningMode
	events       []agent.ExecutionEvent
	dropped      int
	closed       bool
	store        *deviceTraceStore
	packets      int
	firstPacket  time.Duration
	starves      int
	starveMax    time.Duration
}

func newDeviceTurnTrace(s *deviceCaptureSession, turn *xiaozhi.Turn, mode xiaozhi.ListeningMode) *deviceTurnTrace {
	return &deviceTurnTrace{
		start: time.Now(), sessionID: s.sessionID, deviceID: s.deviceID,
		deviceTypeID: s.deviceTypeID, number: turn.Number(), mode: mode, store: s.traces,
	}
}

func (t *deviceTurnTrace) record(event agent.ExecutionEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if len(t.events) >= maxDeviceTraceEvents {
		t.dropped++
		return
	}
	event.Input, event.Output, event.Error = "", "", ""
	if event.Failure != nil {
		failure := *event.Failure
		failure.Message = ""
		event.Failure = &failure
		event.Error = failure.Code
	}
	t.events = append(t.events, event)
}

func (t *deviceTurnTrace) packet() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.packets == 0 {
		t.firstPacket = time.Since(t.start)
	}
	t.packets++
}

// starve records a provider gap between downlink packets. Gaps long enough
// to drain the firmware buffer are the server-side signature of audible stutter.
func (t *deviceTurnTrace) starve(gap time.Duration) {
	if gap <= playbackStarveGap {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.starves++
	t.starveMax = max(t.starveMax, gap)
}

func (t *deviceTurnTrace) finish(stage string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.closed = true
	event := log.Info()
	if err != nil {
		event = log.Warn()
	}
	id := fmt.Sprintf("%s:%d", t.sessionID, t.number)
	failure := agent.DescribeExecutionFailure(err, id, stage)
	if failure != nil {
		failure.Message = ""
	}
	if t.store != nil {
		t.store.add(DeviceTrace{
			RequestID: id, SessionID: t.sessionID, DeviceID: t.deviceID, DeviceTypeID: t.deviceTypeID,
			Turn: t.number, Mode: t.mode, Stage: stage, StartedAt: t.start,
			DurationMS: time.Since(t.start).Milliseconds(), FirstDownlinkMS: t.firstPacket.Milliseconds(),
			DownlinkPackets: t.packets, DownlinkStarves: t.starves,
			DownlinkStarveMaxMS: t.starveMax.Milliseconds(), DroppedEvents: t.dropped, Events: t.events, Failure: failure,
		})
	}
	event.Str("device_session_id", t.sessionID).Int64("device_id", t.deviceID).
		Int64("device_type_id", t.deviceTypeID).Uint64("turn", t.number).
		Str("mode", string(t.mode)).Str("stage", stage).Str("request_id", id).
		Int64("duration_ms", time.Since(t.start).Milliseconds()).
		Int64("first_downlink_ms", t.firstPacket.Milliseconds()).Int("downlink_packets", t.packets).
		Int("downlink_starves", t.starves).Int64("downlink_starve_max_ms", t.starveMax.Milliseconds()).
		Int("dropped_events", t.dropped).Interface("execution_events", t.events).
		Interface("execution_failure", failure).Msg("device voice execution")
}
