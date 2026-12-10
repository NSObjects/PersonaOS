package devicehttp

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConnectionRegistryExcludesDuplicateInstance(t *testing.T) {
	var registry connectionRegistry
	var accepted atomic.Int32
	var winner atomic.Pointer[connectionLease]
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			if lease, err := registry.acquire(1, t.Context(), func() {}); err == nil {
				accepted.Add(1)
				winner.Store(lease)
			}
		})
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("concurrent connections accepted: %d", accepted.Load())
	}
	registry.release(1, winner.Load())
	if _, err := registry.acquire(1, t.Context(), func() {}); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionRegistryBoundedCapacity(t *testing.T) {
	var registry connectionRegistry
	var first *connectionLease
	for id := int64(1); id <= maxDeviceConnections; id++ {
		lease, err := registry.acquire(id, t.Context(), func() {})
		if err != nil {
			t.Fatal(err)
		}
		if id == 1 {
			first = lease
		}
	}
	if _, err := registry.acquire(maxDeviceConnections+1, t.Context(), func() {}); err == nil {
		t.Fatal("connection capacity exceeded")
	}
	registry.release(1, first)
	if _, err := registry.acquire(maxDeviceConnections+1, t.Context(), func() {}); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryDisconnectCancelsWithoutReleasingLease(t *testing.T) {
	var registry connectionRegistry
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lease, err := registry.acquire(1, ctx, cancel)
	if err != nil {
		t.Fatal(err)
	}
	if !registry.publish(1, lease, "first", 2, false) {
		t.Fatal("publish failed")
	}
	registry.disconnect(1)
	registry.disconnect(1)
	if ctx.Err() == nil {
		t.Fatal("disconnect did not cancel active connection")
	}
	if _, ok := registry.onlineSession(1); ok {
		t.Fatal("revoked session remained online")
	}
	if _, err := registry.acquire(1, t.Context(), func() {}); err == nil {
		t.Fatal("revocation released a connection before cleanup")
	}
	registry.release(1, lease)
	if _, err := registry.acquire(1, t.Context(), func() {}); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryGenerationFence(t *testing.T) {
	var registry connectionRegistry
	old, err := registry.acquire(1, t.Context(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.onlineSession(1); ok {
		t.Fatal("unnegotiated session visible")
	}
	if !registry.publish(1, old, "old", 2, false) || registry.publish(1, old, "replacement", 2, false) {
		t.Fatal("session publication must be single assignment")
	}
	registry.retire(1, old)
	if _, ok := registry.onlineSession(1); ok || registry.publish(1, old, "resurrected", 2, false) {
		t.Fatal("retired session visible or resurrected")
	}
	registry.release(1, old)
	current, err := registry.acquire(1, t.Context(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	if !registry.publish(1, current, "new", 2, false) {
		t.Fatal("publish new session failed")
	}
	registry.retire(1, old)
	registry.release(1, old)
	if registry.publish(1, old, "stale", 2, false) {
		t.Fatal("stale lease published")
	}
	if got, ok := registry.onlineSession(1); !ok || got != "new" {
		t.Fatalf("new session lost: %q, %v", got, ok)
	}
}

func TestRegistryCanceledBeforePublish(t *testing.T) {
	var registry connectionRegistry
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lease, err := registry.acquire(1, ctx, cancel)
	if err != nil {
		t.Fatal(err)
	}
	registry.disconnect(1)
	if registry.publish(1, lease, "late", 2, false) {
		t.Fatal("revocation during handshake allowed publication")
	}
	if _, ok := registry.onlineSession(1); ok {
		t.Fatal("canceled lease is visible")
	}
}
