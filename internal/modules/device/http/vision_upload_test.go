package devicehttp

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	uploadTestPath    = "/api/device/vision/frame"
	uploadTestSession = "upload-camera"
	uploadTestMAC     = "aa:bb:cc:dd:ee:ff"
)

type uploadFixture struct {
	h         *SocketHandler
	e         *echo.Echo
	token     string
	device    domain.Instance
	snapshot  atomic.Pointer[catalog.PublishedDeviceConfig]
	authCalls atomic.Int32
	revokeAt  int32
}

type trackedBody struct {
	*bytes.Reader
	closed atomic.Bool
}

func (b *trackedBody) Close() error {
	b.closed.Store(true)
	return nil
}

func newUploadFixture(t *testing.T) *uploadFixture {
	t.Helper()
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	f := &uploadFixture{
		token: token, e: echo.New(),
		device: domain.Instance{ID: 1, MAC: uploadTestMAC, DeviceTypeID: 2, Enabled: true, TokenHash: hash},
	}
	f.h = NewSocket(func(_ context.Context, mac, secret string) (domain.Instance, error) {
		calls := f.authCalls.Add(1)
		if mac != f.device.MAC || (f.revokeAt > 0 && calls >= f.revokeAt) {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		if _, err := f.device.Authenticate(secret); err != nil {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return f.device, nil
	}, func(context.Context, int64) error { return nil }).WithVisionConfig(
		func(context.Context, int64) (catalog.PublishedDeviceConfig, error) { return *f.snapshot.Load(), nil },
		"wss://persona.example/api/device/ws",
	)
	cfg := visionPublishedFixture(2, 1, true)
	f.snapshot.Store(&cfg)
	lease := visionRegistryFixture(t, &f.h.connections, 1, 2, uploadTestSession, true)
	lease.vision.authorize = func(ctx context.Context) error {
		return f.h.authorize(ctx, f.device, xiaozhi.Credentials{MAC: uploadTestMAC, Token: f.token})
	}
	f.h.ApplyVisionConfig(cfg)
	RegisterSocket(f.e.Group("/api"), f.h)
	return f
}

func (f *uploadFixture) request(data []byte, seq int) *http.Request {
	r := httptest.NewRequest(http.MethodPost, uploadTestPath, bytes.NewReader(data))
	r.Header.Set(xiaozhi.DeviceIDHeader, uploadTestMAC)
	r.Header.Set(xiaozhi.ClientIDHeader, "test-client")
	r.Header.Set("Authorization", "Bearer "+f.token)
	r.Header.Set("Content-Type", "image/jpeg")
	r.Header.Set(visionSessionHeader, uploadTestSession)
	r.Header.Set(visionRevisionHeader, "1")
	r.Header.Set(visionSequenceHeader, strconv.Itoa(seq))
	return r
}

func (f *uploadFixture) assertStatus(t *testing.T, r *http.Request, want int) {
	t.Helper()
	rec := httptest.NewRecorder()
	f.e.ServeHTTP(rec, r)
	if rec.Code != want || rec.Header().Get(cacheControlHeader) != cacheControlNoStore {
		t.Fatalf("status=%d want=%d, cache=%q", rec.Code, want, rec.Header().Get(cacheControlHeader))
	}
}

func TestVisionUploadHTTP(t *testing.T) {
	f := newUploadFixture(t)
	data := registryJPEG(t)
	f.assertStatus(t, f.request(data, 1), http.StatusNoContent)
	if got := f.authCalls.Load(); got != 2 {
		t.Fatalf("authentication calls = %d, want 2", got)
	}
	link := f.h.connections.visionFor(1, uploadTestSession)
	frame, err := link.frames.Latest(uploadTestSession, 1, time.Now())
	if err != nil || frame.Sequence != 1 || !bytes.Equal(frame.JPEG, data) {
		t.Fatalf("uploaded frame missing: %v", err)
	}
	f.assertStatus(t, f.request(data, 2), http.StatusNoContent)
	f.assertStatus(t, f.request(data, 3), http.StatusTooManyRequests)
	disabled := visionPublishedFixture(2, 2, false)
	f.snapshot.Store(&disabled) // Simulate DB commit before publication callback.
	f.assertStatus(t, f.request(data, 3), http.StatusConflict)
	r := f.request(data, 3)
	r.Header.Set(visionRevisionHeader, "2")
	f.assertStatus(t, r, http.StatusForbidden)
}

func TestVisionUploadScopesSessionToAuthenticatedDevice(t *testing.T) {
	f := newUploadFixture(t)
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	other := domain.Instance{
		ID: 2, DeviceTypeID: f.device.DeviceTypeID, MAC: "aa:bb:cc:dd:ee:01", Enabled: true, TokenHash: hash,
	}
	const otherSession = "second-camera"
	visionRegistryFixture(t, &f.h.connections, other.ID, other.DeviceTypeID, otherSession, true)
	authenticate := f.h.authenticate
	f.h.authenticate = func(ctx context.Context, mac, secret string) (domain.Instance, error) {
		if mac != other.MAC {
			return authenticate(ctx, mac, secret)
		}
		if _, err := other.Authenticate(secret); err != nil {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return other, nil
	}
	f.h.ApplyVisionConfig(*f.snapshot.Load())

	jpeg := registryJPEG(t)
	f.assertStatus(t, f.request(jpeg, 1), http.StatusNoContent)
	foreign := f.request(jpeg, 2)
	foreign.Header.Set(xiaozhi.DeviceIDHeader, other.MAC)
	foreign.Header.Set("Authorization", "Bearer "+token)
	f.assertStatus(t, foreign, http.StatusConflict)

	own := f.request(jpeg, 1)
	own.Header.Set(xiaozhi.DeviceIDHeader, other.MAC)
	own.Header.Set("Authorization", "Bearer "+token)
	own.Header.Set(visionSessionHeader, otherSession)
	f.assertStatus(t, own, http.StatusNoContent)
	camera := f.h.connections.visionFor(f.device.ID, uploadTestSession)
	frame, err := camera.frames.Latest(uploadTestSession, 1, time.Now())
	if err != nil || frame.Sequence != 1 {
		t.Fatalf("first device frame sequence = %d, err = %v, want sequence 1 with no error", frame.Sequence, err)
	}
}

func TestVisionUploadRateAllowsJitterAndBoundsBursts(t *testing.T) {
	f := newUploadFixture(t)
	policy := catalog.VisionConfig{Enabled: true, IntervalMS: 1000}
	start := time.Now()
	for i, tc := range []struct {
		after time.Duration
		busy  bool
	}{
		{0, false},
		{370 * time.Millisecond, false},
		{499 * time.Millisecond, true},
		{500 * time.Millisecond, false},
		{999 * time.Millisecond, true},
		{time.Second, false},
		{3 * time.Second, false},
		{3 * time.Second, false},
		{3 * time.Second, true},
	} {
		in := visionUploadRequest{sessionID: uploadTestSession, revision: 1, sequence: uint64(i + 1)}
		_, release, err := f.h.connections.reserveVisionUpload(f.device, in, policy, start.Add(tc.after))
		if release != nil {
			release()
		}
		if tc.busy && !errors.Is(err, vision.ErrBusy) || !tc.busy && err != nil {
			t.Errorf("at %v attempt %d got %v, want busy=%t", tc.after, i+1, err, tc.busy)
		}
	}
}

func TestVisionUploadHTTPRejectsInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
		want   int
	}{
		{name: "credential", change: func(r *http.Request) { r.Header.Del("Authorization") }, want: http.StatusUnauthorized},
		{name: "session", change: func(r *http.Request) { r.Header.Set(visionSessionHeader, "foreign") }, want: http.StatusConflict},
		{name: "sequence", change: func(r *http.Request) { r.Header.Set(visionSequenceHeader, "0") }, want: http.StatusBadRequest},
		{name: "size", change: func(r *http.Request) { r.ContentLength = vision.MaxFrameBytes + 1 }, want: http.StatusRequestEntityTooLarge},
		{name: "unknown length", change: func(r *http.Request) { r.ContentLength = -1 }, want: http.StatusBadRequest},
		{name: "wrong media type", change: func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, want: http.StatusBadRequest},
		{name: "invalid jpeg", change: func(*http.Request) {}, want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadFixture(t)
			r := f.request([]byte("invalid"), 1)
			tc.change(r)
			f.assertStatus(t, r, tc.want)
		})
	}
}

func TestVisionUploadClosesBodyOnEarlyRejection(t *testing.T) {
	f := newUploadFixture(t)
	body := &trackedBody{Reader: bytes.NewReader([]byte("invalid"))}
	r := f.request(nil, 1)
	r.Body = body
	r.ContentLength = int64(len("invalid"))
	r.Header.Set("Content-Type", "text/plain")
	f.assertStatus(t, r, http.StatusBadRequest)
	if !body.closed.Load() {
		t.Fatal("request body was not closed after early rejection")
	}
}

func TestVisionUploadHandlesNilBody(t *testing.T) {
	f := newUploadFixture(t)
	r := f.request(nil, 1)
	r.Body = nil
	r.ContentLength = 0
	f.assertStatus(t, r, http.StatusBadRequest)
}

func TestVisionUploadRechecksRevokedCredential(t *testing.T) {
	f := newUploadFixture(t)
	f.revokeAt = 2
	f.assertStatus(t, f.request(registryJPEG(t), 1), http.StatusUnauthorized)
	link := f.h.connections.visionFor(1, uploadTestSession)
	if _, err := link.frames.Latest(uploadTestSession, 1, time.Now()); !errors.Is(err, vision.ErrNoFrame) {
		t.Fatalf("revoked upload published: %v", err)
	}
}

func TestVisionUploadSlotSurvivesReconnect(t *testing.T) {
	f := newUploadFixture(t)
	r := &f.h.connections
	in := visionUploadRequest{sessionID: uploadTestSession, revision: 1, sequence: 1}
	policy := catalog.VisionConfig{Enabled: true}
	_, release, err := r.reserveVisionUpload(f.device, in, policy, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	r.mu.Lock()
	old := r.active[f.device.ID]
	r.mu.Unlock()
	r.release(f.device.ID, old)
	in.sessionID = "new-upload-camera"
	visionRegistryFixture(t, r, f.device.ID, f.device.DeviceTypeID, in.sessionID, true)
	f.h.ApplyVisionConfig(*f.snapshot.Load())
	if _, _, err := r.reserveVisionUpload(f.device, in, policy, time.Now()); !errors.Is(err, vision.ErrBusy) {
		t.Fatalf("reconnect bypassed old in-flight slot: %v", err)
	}
	release()
	_, done, err := r.reserveVisionUpload(f.device, in, policy, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	done()
}

func TestVisionCommitHoldsAuthorityGuard(t *testing.T) {
	f := newUploadFixture(t)
	in := visionUploadRequest{
		credentials: xiaozhi.Credentials{MAC: uploadTestMAC, Token: f.token},
		sessionID:   uploadTestSession,
		revision:    1,
		sequence:    1,
	}
	u, release, err := f.h.connections.reserveVisionUpload(f.device, in, catalog.VisionConfig{Enabled: true}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	err = u.CommitGuarded(registryJPEG(t), time.Now(), func(commit func() error) error {
		return f.h.guardVisionCommit(t.Context(), f.device, in, func() error {
			if f.h.visionAuthority.TryLock() {
				f.h.visionAuthority.Unlock()
				t.Error("managed mutation could enter during final frame commit")
			}
			return commit()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	unlock := f.h.LockVisionAuthority()
	disabled := visionPublishedFixture(2, 2, false)
	f.snapshot.Store(&disabled)
	f.h.ApplyVisionConfig(disabled)
	unlock()
	link := f.h.connections.visionFor(1, uploadTestSession)
	if _, err := link.frames.Latest(uploadTestSession, 1, time.Now()); !errors.Is(err, vision.ErrStale) {
		t.Fatalf("old frame survived publication: %v", err)
	}
}

func TestVisionCommitRejectsRetiredLease(t *testing.T) {
	f := newUploadFixture(t)
	in := visionUploadRequest{sessionID: uploadTestSession, revision: 1, sequence: 1}
	link := f.h.connections.visionFor(1, uploadTestSession)
	f.h.Disconnect(1)
	called := false
	err := f.h.connections.commitVisionUpload(f.device, in, func() error {
		called = true
		return nil
	})
	if !errors.Is(err, vision.ErrStale) || called || link == nil {
		t.Fatalf("retired lease entered commit: %v, called=%v", err, called)
	}
}
