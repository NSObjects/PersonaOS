package devicehttp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

func TestManagedVisionReadLifecycle(t *testing.T) {
	f := newUploadFixture(t)
	status, data, err := f.h.ReadVision(t.Context(), 1, false)
	if err != nil || !status.Online || !status.Negotiated || !status.Enabled ||
		status.Delivery != vision.SyncPending || status.Frame.Fresh || len(data) != 0 {
		t.Fatalf("initial status=%+v err=%v", status, err)
	}
	assertManagedVisionFrameLifecycle(t, f)
}

func assertManagedVisionFrameLifecycle(t *testing.T, f *uploadFixture) {
	t.Helper()
	jpeg := registryJPEG(t)
	f.assertStatus(t, f.request(jpeg, 1), http.StatusNoContent)
	status, data, err := f.h.ReadVision(t.Context(), 1, false)
	if err != nil || !status.Frame.Fresh || status.Frame.Sequence != 1 ||
		status.Frame.Accepted != 1 || status.Frame.Width != 16 || len(data) != 0 {
		t.Fatalf("metadata status=%+v err=%v", status, err)
	}
	status, data, err = f.h.ReadVision(t.Context(), 1, true)
	if err != nil || !status.Frame.Fresh || !bytes.Equal(data, jpeg) {
		t.Fatalf("preview status=%+v err=%v", status, err)
	}
	camera := f.h.connections.visionFor(1, uploadTestSession)
	camera.frames.Prune(time.Now().Add(time.Minute))
	status, data, err = f.h.ReadVision(t.Context(), 1, true)
	if err != nil || status.Frame.Fresh || status.Frame.Accepted != 1 || len(data) != 0 {
		t.Fatalf("expired preview status=%+v err=%v", status, err)
	}
}

func TestManagedVisionReadRejectsOldPolicyAndRetiredLease(t *testing.T) {
	f := newUploadFixture(t)
	f.assertStatus(t, f.request(registryJPEG(t), 1), http.StatusNoContent)
	disabled := visionPublishedFixture(2, 2, false)
	f.snapshot.Store(&disabled)
	status, data, err := f.h.ReadVision(t.Context(), 1, true)
	if err != nil || status.Enabled || status.Frame.Fresh || len(data) != 0 {
		t.Fatalf("old revision exposed: %+v, %v", status, err)
	}
	f.h.Disconnect(1)
	status, data, err = f.h.ReadVision(t.Context(), 1, true)
	if err != nil || status.Online || status.Negotiated || len(data) != 0 {
		t.Fatalf("retired lease exposed: %+v, %v", status, err)
	}
}

func TestManagedVisionFrameHTTP(t *testing.T) {
	f := newUploadFixture(t)
	Register(f.e.Group("/api"), New(nil, nil).WithVisionRead(f.h.ReadVision))
	const path = "/api/device-instances/1/vision/frame"
	check := func(want int, jpeg []byte) {
		t.Helper()
		rec := httptest.NewRecorder()
		f.e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want || !bytes.Equal(rec.Body.Bytes(), jpeg) ||
			rec.Header().Get(cacheControlHeader) != cacheControlNoStore {
			t.Fatalf("preview status=%d want=%d", rec.Code, want)
		}
		if want == http.StatusOK && rec.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatal("preview did not return JPEG")
		}
	}
	check(http.StatusNotFound, nil)
	jpeg := registryJPEG(t)
	f.assertStatus(t, f.request(jpeg, 1), http.StatusNoContent)
	check(http.StatusOK, jpeg)
	f.h.Disconnect(1)
	check(http.StatusNotFound, nil)
}
