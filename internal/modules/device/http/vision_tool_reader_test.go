package devicehttp

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

func TestDeviceViewReaderFreshFrameAndExpiry(t *testing.T) {
	f := newUploadFixture(t)
	camera := f.h.connections.visionFor(1, uploadTestSession)
	read := f.h.deviceViewReader(1, 2, uploadTestSession, camera)
	if _, err := read(t.Context(), 1); !errors.Is(err, vision.ErrNoFrame) {
		t.Fatalf("empty camera: %v", err)
	}
	jpeg := registryJPEG(t)
	f.assertStatus(t, f.request(jpeg, 1), http.StatusNoContent)
	frame, err := read(t.Context(), 1)
	if err != nil || frame.SessionID != uploadTestSession || frame.Revision != 1 || !bytes.Equal(frame.JPEG, jpeg) {
		t.Fatalf("expected current authorized frame: %v", err)
	}
	camera.frames.Prune(time.Now().Add(time.Minute))
	if _, err := read(t.Context(), 1); !errors.Is(err, vision.ErrNoFrame) {
		t.Fatalf("expired camera: %v", err)
	}
}

func TestDeviceViewReaderFencesAuthority(t *testing.T) {
	const (
		credentialCase = "credential"
		disabledCase   = "disabled"
	)
	for _, name := range []string{"revision", disabledCase, credentialCase, "disconnect", "cancel"} {
		t.Run(name, func(t *testing.T) {
			f := newUploadFixture(t)
			f.assertStatus(t, f.request(registryJPEG(t), 1), http.StatusNoContent)
			camera := f.h.connections.visionFor(1, uploadTestSession)
			read := f.h.deviceViewReader(1, 2, uploadTestSession, camera)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "revision":
				cfg := visionPublishedFixture(2, 2, true)
				f.snapshot.Store(&cfg)
			case disabledCase:
				cfg := visionPublishedFixture(2, 2, false)
				f.snapshot.Store(&cfg)
			case credentialCase:
				f.revokeAt = f.authCalls.Load() + 1
			case "disconnect":
				f.h.Disconnect(1)
			case "cancel":
				cancel()
			}
			frame, err := read(ctx, 1)
			if err == nil || len(frame.JPEG) != 0 {
				t.Fatal("unauthorized image escaped")
			}
		})
	}
}

func TestDeviceViewReaderCannotFollowReconnect(t *testing.T) {
	f := newUploadFixture(t)
	r := &f.h.connections
	oldCamera := r.visionFor(1, uploadTestSession)
	oldRead := f.h.deviceViewReader(1, 2, uploadTestSession, oldCamera)
	f.assertStatus(t, f.request(registryJPEG(t), 1), http.StatusNoContent)
	r.mu.Lock()
	old := r.active[f.device.ID]
	r.mu.Unlock()
	r.release(f.device.ID, old)

	const newSession = "replacement-view-session"
	lease := visionRegistryFixture(t, r, f.device.ID, f.device.DeviceTypeID, newSession, true)
	lease.vision.authorize = oldCamera.authorize
	f.h.ApplyVisionConfig(*f.snapshot.Load())
	jpeg := registryJPEG(t)
	req := f.request(jpeg, 1)
	req.Header.Set(visionSessionHeader, newSession)
	f.assertStatus(t, req, http.StatusNoContent)
	frame, err := oldRead(t.Context(), 1)
	if !errors.Is(err, vision.ErrStale) || len(frame.JPEG) != 0 {
		t.Fatalf("old reader followed reconnect: %v", err)
	}
	newRead := f.h.deviceViewReader(1, 2, newSession, lease.vision)
	frame, err = newRead(t.Context(), 1)
	if err != nil || frame.SessionID != newSession || !bytes.Equal(frame.JPEG, jpeg) {
		t.Fatalf("new reader failed: %v", err)
	}
}
