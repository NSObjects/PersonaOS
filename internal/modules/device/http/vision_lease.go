package devicehttp

import (
	"context"
	"errors"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// visionFor returns the exact negotiated lease's frame store. The store
// remains fenced after retirement even if a caller has retained its pointer.
// Future ingress and readers must also revalidate published authorization.
func (r *connectionRegistry) visionFor(id int64, sessionID string) *vision.Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.active[id]
	if lease == nil || lease.retired || lease.ctx.Err() != nil || sessionID == "" || lease.sessionID != sessionID {
		return nil
	}
	return lease.vision
}

// applyVisionConfig serializes lease retirement with local revision changes.
// An older publication callback can arrive after a newer one; the frame
// store rejects it rather than resurrecting an older grant.
func (r *connectionRegistry) applyVisionConfig(snapshot catalog.PublishedDeviceConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, lease := range r.active {
		if lease.deviceTypeID != snapshot.DeviceType.ID || lease.vision == nil || lease.retired || lease.ctx.Err() != nil {
			continue
		}
		applyVisionPolicy(lease.vision, snapshot)
	}
}

func applyVisionPolicy(frames *vision.Session, snapshot catalog.PublishedDeviceConfig) {
	policy := snapshot.Capabilities.Vision
	if snapshot.Version <= 0 || (policy.Enabled && !snapshot.DeviceType.HasCamera) {
		frames.Close()
		return
	}
	if err := frames.Configure(uint64(snapshot.Version), policy); err != nil && !errors.Is(err, vision.ErrStale) {
		frames.Close()
	}
}

// startVisionLease runs only for negotiated vision sessions. Register the
// disabled lease before reading the snapshot so a concurrent publication
// cannot be missed; the revision fence rejects out-of-order initial loads.
// No image data or network writer is involved in this cleanup loop.
func (h *SocketHandler) startVisionLease(ctx context.Context, device domain.Instance, sessionID string) func() {
	frames := h.connections.visionFor(device.ID, sessionID)
	if frames == nil {
		return func() {}
	}
	if h.visionConfig != nil {
		snapshot, err := h.visionConfig(ctx, device.DeviceTypeID)
		if err == nil && snapshot.DeviceType.ID == device.DeviceTypeID {
			applyVisionPolicy(frames, snapshot)
		}
	}
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case now := <-ticker.C:
				frames.Prune(now)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
