package devicehttp

import (
	"sync"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// reserveVisionUpload limits active uploads across reconnects. The global
// limit also bounds stale in-flight HTTP requests after lease retirement.
// Never hold the registry lock while reading or decoding a request body.
func (r *connectionRegistry) reserveVisionUpload(device domain.Instance, in visionUploadRequest, policy catalog.VisionConfig, now time.Time) (*vision.Upload, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.active[device.ID]
	if lease == nil || lease.retired || lease.ctx.Err() != nil ||
		lease.sessionID != in.sessionID || lease.deviceTypeID != device.DeviceTypeID {
		return nil, nil, vision.ErrStale
	}
	camera := lease.vision
	if camera == nil {
		return nil, nil, vision.ErrDisabled
	}
	if _, busy := r.uploads[device.ID]; busy || len(r.uploads) >= maxDeviceConnections {
		return nil, nil, vision.ErrBusy
	}
	// Allow two arrivals to bunch after a slow request. Charge each admission
	// against the next slot to bound sustained load, including malformed JPEGs.
	minInterval := time.Duration(policy.EffectiveIntervalMS()) * time.Millisecond / 2
	if now.Before(camera.nextUpload.Add(-minInterval)) {
		return nil, nil, vision.ErrBusy
	}
	upload, err := camera.frames.BeginUpload(in.sessionID, in.revision, in.sequence)
	if err != nil {
		return nil, nil, err
	}
	if r.uploads == nil {
		r.uploads = make(map[int64]struct{})
	}
	r.uploads[device.ID] = struct{}{}
	if camera.nextUpload.Before(now) {
		camera.nextUpload = now
	}
	camera.nextUpload = camera.nextUpload.Add(minInterval)
	return upload, sync.OnceFunc(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		upload.Release()
		delete(r.uploads, device.ID)
	}), nil
}

// commitVisionUpload fences a canceled/retired lease even before its reader
// finishes cleanup. The caller has already rechecked authoritative policy.
// Lock order: authority guard -> registry -> frame. No database or IO here.
func (r *connectionRegistry) commitVisionUpload(device domain.Instance, in visionUploadRequest, commit func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease := r.active[device.ID]
	if lease == nil || lease.retired || lease.ctx.Err() != nil ||
		lease.sessionID != in.sessionID || lease.deviceTypeID != device.DeviceTypeID || lease.vision == nil {
		return vision.ErrStale
	}
	return commit()
}
