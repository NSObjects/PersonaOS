package devicehttp

import "time"

// This conservative connection-local Demo budget limits command submission,
// not physical completion. ACKs do not replenish it. It is not a safety
// interlock and cannot account for motion initiated outside this connection.
const demoActionInterval = 3 * time.Second

// deviceActionWindow is protected by deviceCaptureSession.actionMu.
type deviceActionWindow struct {
	turn uint64
	at   time.Time
}

func (w deviceActionWindow) allows(turn uint64, now time.Time) bool {
	return w.turn != turn && (w.at.IsZero() || now.Sub(w.at) >= demoActionInterval)
}

func (w *deviceActionWindow) record(turn uint64, now time.Time) {
	w.turn, w.at = turn, now
}
