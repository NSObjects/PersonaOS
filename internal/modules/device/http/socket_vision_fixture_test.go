package devicehttp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// TestPhysicalVision is a LAN-only acceptance run. The board must trust this
// fixture's certificate. Never write JPEGs, audio, credentials or MACs to logs.
func TestPhysicalVision(t *testing.T) {
	addr := os.Getenv("PERSONAOS_TEST_VISION_ADDR")
	if addr == "" {
		t.Skip("requires a physical camera, test certificate and private LAN")
	}
	ip, err := netip.ParseAddrPort(addr)
	if err != nil || !ip.Addr().Is4() || !ip.Addr().IsPrivate() || ip.Port() == 0 {
		t.Fatal("want private IPv4 and port")
	}
	mac, err := domain.NormalizeMAC(os.Getenv(fixtureMACEnv))
	if err != nil {
		t.Fatal(err)
	}
	e, h := physicalFixtureHandler(t, addr, mac, loadFixturePCM(t))
	f := &visionWireFixture{h: h}
	f.apply(1, false)
	h.WithVisionConfig(func(context.Context, int64) (catalog.PublishedDeviceConfig, error) {
		return *f.snapshot.Load(), nil
	}, "wss://"+addr+deviceSocketPath)
	var uploads atomic.Int64
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == uploadTestPath {
				uploads.Add(1)
			}
			e.ServeHTTP(w, r)
		}),
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	// Shutdown closes the listener, Disconnect retires the hijacked WebSocket.
	done := make(chan error, 1)
	go func() {
		done <- server.ServeTLS(listener, os.Getenv("PERSONAOS_TEST_VISION_CERT"), os.Getenv("PERSONAOS_TEST_VISION_KEY"))
	}()
	defer func() {
		h.Disconnect(7)
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	}()
	t.Logf("waiting for board at https://%s/api/device/ota", addr)
	waitVisionStatus(t, h, 1, vision.SyncStopped, 5*time.Minute)
	checkVisionCycles(t, f, &uploads)
	h.Disconnect(7)
	waitVisionStatus(t, h, 21, vision.SyncStopped, 45*time.Second)
	f.apply(22, true)
	waitVisionStatus(t, h, 22, vision.SyncRunning, 3*time.Second)
	soakPhysicalVision(t, h)
	f.apply(23, false)
	waitVisionStatus(t, h, 23, vision.SyncStopped, 3*time.Second)
	for _, trace := range h.RecentTraces(7) {
		t.Logf("voice mode=%s stage=%s packets=%d first_ms=%d duration_ms=%d", trace.Mode, trace.Stage, trace.DownlinkPackets, trace.FirstDownlinkMS, trace.DurationMS)
	}
}

func waitVisionStatus(t *testing.T, h *SocketHandler, revision uint64, want vision.SyncStatus, timeout time.Duration) {
	t.Helper()
	start := time.Now()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-tick.C:
		}
		status, _, err := h.ReadVision(t.Context(), 7, false)
		if err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		if status.Revision == revision && (status.Delivery == want || want == "fresh" && status.Frame.Fresh) {
			t.Logf("revision=%d state=%s elapsed=%s accepted=%d size=%dx%d", revision, want, elapsed.Round(time.Millisecond), status.Frame.Accepted, status.Frame.Width, status.Frame.Height)
			return
		}
		if elapsed >= timeout || status.Delivery == vision.SyncError {
			t.Fatalf("got %+v after %s, want revision %d %s", status, elapsed, revision, want)
		}
	}
}

func soakPhysicalVision(t *testing.T, h *SocketHandler) {
	t.Helper()
	session := h.connections.visionReadLease(7).id
	start := time.Now()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for second := 1; second <= 1800; second++ {
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-tick.C:
		}
		state, _, err := h.ReadVision(t.Context(), 7, false)
		if err != nil || !state.Online || h.connections.visionReadLease(7).id != session ||
			state.Revision != 22 || state.Delivery != vision.SyncRunning {
			t.Fatalf("got %+v err=%v, want uninterrupted vision session", state, err)
		}
		frame := state.Frame
		if second%60 == 0 || second == 1 {
			t.Logf("soak seconds=%.1f seq=%d accepted=%d rejected=%d last=%d size=%dx%d fps=%.3f", time.Since(start).Seconds(), frame.Sequence, frame.Accepted, frame.Rejected, frame.LastError, frame.Width, frame.Height, float64(frame.Accepted)/time.Since(start).Seconds())
		}
		if second == 1800 && (!frame.Fresh || frame.Width != 640 || frame.Height != 480 || frame.Accepted < 1710) {
			t.Errorf("got %+v, want fresh VGA and >=1710 accepted in 30 minutes", frame)
		}
	}
}

func checkVisionCycles(t *testing.T, f *visionWireFixture, uploads *atomic.Int64) {
	t.Helper()
	h := f.h
	for i := int64(2); i <= 20; i += 2 {
		f.apply(i, true)
		waitVisionStatus(t, h, uint64(i), vision.SyncRunning, 3*time.Second)
		waitVisionStatus(t, h, uint64(i), "fresh", 8*time.Second)
		f.apply(i+1, false)
		waitVisionStatus(t, h, uint64(i+1), vision.SyncStopped, 3*time.Second)
		before := uploads.Load()
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(1200 * time.Millisecond):
		}
		if uploads.Load() != before {
			t.Errorf("revision %d got new request after disable, want none", i+1)
		}
	}
}
