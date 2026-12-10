package devicehttp

import (
	"context"
	"sync"

	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const maxDeviceConnections = 64

// connectionLease is the identity of one reserved connection slot. All mutable
// fields are owned by connectionRegistry.mu. The lease stays reserved until
// its handler and workers exit, even after it is no longer online.
type connectionLease struct {
	ctx          context.Context
	cancel       context.CancelFunc
	sessionID    string
	deviceTypeID int64
	retired      bool
	vision       *vision.Session
}

// connectionRegistry limits local hardware sessions. The same instance may
// reconnect after its old handler releases the slot, never concurrently.
type connectionRegistry struct {
	mu     sync.Mutex
	active map[int64]*connectionLease
}

func (r *connectionRegistry) acquire(id int64, ctx context.Context, cancel context.CancelFunc) (*connectionLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.active[id]; ok {
		return nil, apperr.NewConflict("device already connected")
	}
	if len(r.active) >= maxDeviceConnections {
		return nil, apperr.NewConflict("device connection capacity reached")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.active == nil {
		r.active = make(map[int64]*connectionLease)
	}
	lease := &connectionLease{ctx: ctx, cancel: cancel}
	r.active[id] = lease
	return lease, nil
}

// publish exposes only a successfully negotiated session. A canceled or
// retired lease cannot be published (including after a concurrent revoke).
func (r *connectionRegistry) publish(id int64, lease *connectionLease, sessionID string, deviceTypeID int64, negotiatedVision bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if lease == nil || r.active[id] != lease || lease.retired ||
		lease.ctx.Err() != nil || sessionID == "" || lease.sessionID != "" {
		return false
	}
	lease.sessionID = sessionID
	lease.deviceTypeID = deviceTypeID
	if negotiatedVision && deviceTypeID > 0 {
		lease.vision = vision.NewSession(id, sessionID)
	}
	return true
}

// onlineSession returns a point-in-time snapshot, not authorization for a later
// side effect. A future data-plane commit must revalidate the session fence.
func (r *connectionRegistry) onlineSession(id int64) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.active[id]
	if lease == nil || lease.retired || lease.ctx.Err() != nil || lease.sessionID == "" {
		return "", false
	}
	return lease.sessionID, true
}

// retire hides the session as soon as the reader exits, before worker cleanup.
func (r *connectionRegistry) retire(id int64, lease *connectionLease) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if lease != nil && r.active[id] == lease {
		lease.retire()
	}
}

// retire is called while the registry lock is held. Close immediately fences
// outstanding image uploads even when their workers have not returned.
func (l *connectionLease) retire() {
	l.retired = true
	if l.vision != nil {
		l.vision.Close()
	}
}

func (r *connectionRegistry) release(id int64, lease *connectionLease) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if lease != nil && r.active[id] == lease {
		lease.retire()
		delete(r.active, id)
	}
}

// disconnect makes the lease unavailable immediately but retains its slot
// until the old connection and all its workers exit.
func (r *connectionRegistry) disconnect(id int64) {
	r.mu.Lock()
	lease := r.active[id]
	if lease != nil {
		lease.retire()
	}
	r.mu.Unlock()
	if lease != nil {
		lease.cancel()
	}
}
