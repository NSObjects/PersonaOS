package devicehttp

import (
	"context"
	"time"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// deviceViewReader is scoped to the exact negotiated lease, not just a device
// ID. Reconnect and policy changes invalidate the old reader.
func (h *SocketHandler) deviceViewReader(id, typeID int64, sessionID string, camera *visionLink) agent.DeviceViewReader {
	return func(ctx context.Context, revision uint64) (vision.Frame, error) {
		return h.readDeviceView(ctx, id, typeID, sessionID, camera, revision)
	}
}

func (h *SocketHandler) readDeviceView(ctx context.Context, id, typeID int64, sessionID string, camera *visionLink, revision uint64) (vision.Frame, error) {
	h.visionAuthority.RLock()
	defer h.visionAuthority.RUnlock()
	if err := ctx.Err(); err != nil {
		return vision.Frame{}, err
	}
	if camera == nil || camera.authorize == nil || h.visionConfig == nil ||
		h.connections.visionFor(id, sessionID) != camera {
		return vision.Frame{}, vision.ErrStale
	}
	if err := camera.authorize(ctx); err != nil {
		return vision.Frame{}, err
	}
	snapshot, err := h.visionConfig(ctx, typeID)
	if err != nil {
		return vision.Frame{}, err
	}
	if snapshot.DeviceType.ID != typeID || snapshot.Version <= 0 || uint64(snapshot.Version) != revision ||
		!snapshot.DeviceType.HasCamera || !snapshot.Capabilities.Vision.Enabled {
		return vision.Frame{}, vision.ErrStale
	}
	if err := ctx.Err(); err != nil {
		return vision.Frame{}, err
	}
	return h.connections.latestDeviceView(id, sessionID, camera, revision)
}

func (r *connectionRegistry) latestDeviceView(id int64, sessionID string, camera *visionLink, revision uint64) (vision.Frame, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.active[id]
	if l == nil || l.retired || l.ctx.Err() != nil || l.sessionID != sessionID || l.vision != camera {
		return vision.Frame{}, vision.ErrStale
	}
	if camera.sync.Snapshot().Config.Revision != revision {
		return vision.Frame{}, vision.ErrStale
	}
	return camera.frames.Latest(sessionID, revision, time.Now())
}
