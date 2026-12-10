package devicehttp

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"testing"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

func visionRegistryFixture(t *testing.T, r *connectionRegistry, id, typeID int64, sessionID string, negotiated bool) *connectionLease {
	t.Helper()
	lease, err := r.acquire(id, t.Context(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	var camera *visionLink
	if negotiated {
		camera, err = newVisionLink(id, sessionID, "wss://persona.example/api/device/ws")
		if err != nil {
			t.Fatal(err)
		}
	}
	if !r.publish(id, lease, sessionID, typeID, camera) {
		t.Fatal("publish failed")
	}
	t.Cleanup(func() { r.release(id, lease) })
	return lease
}

func visionPublishedFixture(typeID, revision int64, enabled bool) catalog.PublishedDeviceConfig {
	return catalog.PublishedDeviceConfig{
		Version: revision, DeviceType: catalog.DeviceType{ID: typeID, HasCamera: true},
		Capabilities: catalog.DeviceTypeCapabilities{
			DeviceTypeID: typeID, Vision: catalog.VisionConfig{Enabled: enabled},
		},
	}
}

func registryJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRegistryVisionPublicationFence(t *testing.T) {
	var r connectionRegistry
	const sessionID = "camera-session"
	visionRegistryFixture(t, &r, 1, 2, sessionID, true)
	visionRegistryFixture(t, &r, 2, 2, "legacy", false)
	visionRegistryFixture(t, &r, 3, 4, "other-camera", true)
	r.applyVisionConfig(visionPublishedFixture(2, 1, true))
	camera := r.visionFor(1, sessionID)
	if camera == nil || r.visionFor(1, "foreign") != nil || r.visionFor(2, "legacy") != nil {
		t.Fatal("vision lease lookup accepted invalid session or capability")
	}
	frames := camera.frames
	other := r.visionFor(3, "other-camera")
	if _, err := other.frames.BeginUpload("other-camera", 1, 1); !errors.Is(err, vision.ErrStale) {
		t.Fatalf("publication crossed device type: %v", err)
	}
	u, err := frames.BeginUpload(sessionID, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.Release)
	r.applyVisionConfig(visionPublishedFixture(2, 2, false))
	r.applyVisionConfig(visionPublishedFixture(2, 1, true))
	config, ok := camera.sync.Next(time.Now())
	if !ok || config.Enabled || config.Revision != 2 {
		t.Fatalf("stale revision changed desired config: %+v, %v", config, ok)
	}
	if err := u.Commit(registryJPEG(t), time.Now()); !errors.Is(err, vision.ErrStale) {
		t.Fatalf("old upload committed after disable: %v", err)
	}
	if _, err := frames.BeginUpload(sessionID, 2, 2); !errors.Is(err, vision.ErrDisabled) {
		t.Fatalf("stale publication resurrected vision: %v", err)
	}
}

func TestRegistryVisionRetireFencesRetainedPointer(t *testing.T) {
	var r connectionRegistry
	const oldID = "old-camera"
	old := visionRegistryFixture(t, &r, 1, 2, oldID, true)
	r.applyVisionConfig(visionPublishedFixture(2, 1, true))
	camera := r.visionFor(1, oldID)
	frames := camera.frames
	u, err := frames.BeginUpload(oldID, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.Release)
	if err := u.Commit(registryJPEG(t), time.Now()); err != nil {
		t.Fatal(err)
	}
	r.disconnect(1)
	if r.visionFor(1, oldID) != nil {
		t.Fatal("revoked vision lease still visible")
	}
	if _, err := frames.Latest(oldID, 1, time.Now()); !errors.Is(err, vision.ErrStale) {
		t.Fatalf("revoked frame still readable: %v", err)
	}
	r.release(1, old)
	visionRegistryFixture(t, &r, 1, 2, "new-camera", true)
	r.applyVisionConfig(visionPublishedFixture(2, 1, true))
	r.retire(1, old)
	if fresh := r.visionFor(1, "new-camera"); fresh == nil || fresh == camera {
		t.Fatal("stale retirement affected new lease")
	}
}

func TestVisionLeaseSendsConfigWithoutVoice(t *testing.T) {
	var r connectionRegistry
	const id = "sync-camera"
	visionRegistryFixture(t, &r, 1, 2, id, true)
	camera := r.visionFor(1, id)
	r.applyVisionConfig(visionPublishedFixture(2, 1, true))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sent := make(chan any, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		camera.run(ctx, func(msg any) error {
			select {
			case sent <- msg:
			case <-ctx.Done():
			}
			return nil
		})
	}()
	select {
	case raw := <-sent:
		msg, ok := raw.(xiaozhi.VisionConfigMessage)
		if !ok || msg.SessionID != id || !msg.Enabled || msg.Revision != 1 {
			t.Fatalf("unexpected config: %+v", raw)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle lease did not send config")
	}
	s := deviceCaptureSession{visionSync: camera.sync}
	ack := xiaozhi.SessionControl{
		Type: xiaozhi.SessionVision, State: xiaozhi.SessionAck,
		SessionID: id, Revision: 1, Status: xiaozhi.VisionRunning,
	}
	if !s.handleSessionControl(ctx, ack) || camera.sync.Snapshot().Status != vision.SyncRunning {
		t.Fatal("configuration ACK did not confirm running")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("vision sender leaked after cancellation")
	}
}
