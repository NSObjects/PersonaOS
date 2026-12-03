package devicehttp

import (
	"context"
	"sync"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const maxDeviceConnections = 64

// connectionRegistry limits local hardware sessions. The same instance may
// reconnect after its old handler releases the slot, never concurrently.
type connectionRegistry struct {
	mu     sync.Mutex
	active map[int64]context.CancelFunc
}

func (r *connectionRegistry) acquire(id int64, cancel context.CancelFunc) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.active[id]; ok {
		return apperr.NewConflict("device already connected")
	}
	if len(r.active) >= maxDeviceConnections {
		return apperr.NewConflict("device connection capacity reached")
	}
	if r.active == nil {
		r.active = make(map[int64]context.CancelFunc)
	}
	r.active[id] = cancel
	return nil
}

func (r *connectionRegistry) release(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, id)
}

// disconnect cancels the lease but retains its slot until the old connection
// and all its workers exit. Reconnect cannot overlap the revoked execution.
func (r *connectionRegistry) disconnect(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cancel := r.active[id]; cancel != nil {
		cancel()
	}
}
