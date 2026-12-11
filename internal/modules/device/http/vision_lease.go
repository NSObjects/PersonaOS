package devicehttp

import (
	"context"
	"errors"
	"sync"
	"time"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// visionLink owns both the frame grant and delivery status for exactly one
// negotiated lease. Publication changes are serialized by the registry.
type visionLink struct {
	frames *vision.Session
	sync   *vision.ConfigSync
	// Immutable before publication; rechecks the negotiated credential.
	authorize func(context.Context) error
	// Guarded by the owning registry lock.
	lastUpload time.Time
}

func newVisionLink(deviceID int64, sessionID, websocketURL string) (*visionLink, error) {
	config, err := vision.NewConfigSync(sessionID, websocketURL)
	if err != nil {
		return nil, err
	}
	return &visionLink{frames: vision.NewSession(deviceID, sessionID), sync: config}, nil
}

// visionFor returns the exact negotiated lease. Its frame store remains
// fenced after retirement even if a caller has retained its pointer.
// Future ingress and readers must also revalidate published authorization.
func (r *connectionRegistry) visionFor(id int64, sessionID string) *visionLink {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.active[id]
	if lease == nil || lease.retired || lease.ctx.Err() != nil || sessionID == "" || lease.sessionID != sessionID {
		return nil
	}
	return lease.vision
}

// applyVisionConfig serializes retirement with revision changes. Older
// callbacks cannot resurrect grants or replace the desired configuration.
func (r *connectionRegistry) applyVisionConfig(snapshot catalog.PublishedDeviceConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, lease := range r.active {
		if lease.deviceTypeID != snapshot.DeviceType.ID || lease.vision == nil || lease.retired || lease.ctx.Err() != nil {
			continue
		}
		lease.vision.apply(snapshot)
	}
}

func (v *visionLink) apply(snapshot catalog.PublishedDeviceConfig) {
	policy := snapshot.Capabilities.Vision
	if snapshot.Version <= 0 || (policy.Enabled && !snapshot.DeviceType.HasCamera) {
		v.frames.Close()
		return
	}
	revision := uint64(snapshot.Version)
	// Invalidate the data plane before making the next config sendable.
	if err := v.frames.Configure(revision, policy); err != nil {
		if !errors.Is(err, vision.ErrStale) {
			v.frames.Close()
		}
		return
	}
	if err := v.sync.Update(revision, policy); err != nil {
		v.frames.Close()
	}
}

// runDeviceSession binds the optional vision lifecycle to the same lease as
// voice. The published policy, not negotiated support, authorizes capture.
func (h *SocketHandler) runDeviceSession(ctx context.Context, s *deviceCaptureSession, device domain.Instance, hello xiaozhi.Hello, lease *connectionLease) {
	var camera *visionLink
	if hello.Features != nil && hello.Features.VisionJPEG {
		var err error
		camera, err = newVisionLink(device.ID, s.sessionID, h.visionURL)
		if err != nil {
			return
		}
	}
	if camera != nil {
		camera.authorize = s.authorize
	}
	if !h.connections.publish(device.ID, lease, s.sessionID, device.DeviceTypeID, camera) {
		return
	}
	if camera != nil {
		ctx = agent.WithDeviceView(ctx, h.deviceViewReader(device.ID, device.DeviceTypeID, s.sessionID, camera))
	}
	stopVision := h.startVisionLease(ctx, device, s)
	defer stopVision()
	s.onDisconnect = func() {
		h.connections.retire(device.ID, lease)
		stopVision()
	}
	s.run(ctx)
}

// startVisionLease registers the disabled lease before reading the snapshot
// so a concurrent publication cannot be missed. Monotonic revisions reject
// a delayed initial read. Only the sender worker performs network IO.
func (h *SocketHandler) startVisionLease(ctx context.Context, device domain.Instance, s *deviceCaptureSession) func() {
	camera := h.connections.visionFor(device.ID, s.sessionID)
	if camera == nil {
		return func() {}
	}
	s.visionSync = camera.sync
	if h.visionConfig != nil {
		loadCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
		snapshot, err := h.visionConfig(loadCtx, device.DeviceTypeID)
		cancel()
		if err == nil && snapshot.DeviceType.ID == device.DeviceTypeID {
			h.connections.applyVisionConfig(snapshot)
		}
	}
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		camera.run(workerCtx, s.writeJSON)
	}()
	return sync.OnceFunc(func() {
		cancel()
		<-done
	})
}

// run performs bounded retries and expiry even when there is no conversation.
// Never hold registry, frame or config locks across WebSocket IO. A failed
// delivery does not itself force-close the voice connection.
func (v *visionLink) run(ctx context.Context, send func(any) error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			v.frames.Prune(now)
			msg, ok := v.sync.Next(now)
			if ok && ctx.Err() == nil {
				if err := send(msg); err != nil {
					continue
				}
			}
		}
	}
}
