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
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			if registry.acquire(1, func() {}) == nil {
				accepted.Add(1)
			}
		})
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("concurrent connections accepted: %d", accepted.Load())
	}
	registry.release(1)
	if err := registry.acquire(1, func() {}); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionRegistryBoundedCapacity(t *testing.T) {
	var registry connectionRegistry
	for id := int64(1); id <= maxDeviceConnections; id++ {
		if err := registry.acquire(id, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.acquire(maxDeviceConnections + 1, func() {}); err == nil {
		t.Fatal("connection capacity exceeded")
	}
	registry.release(1)
	if err := registry.acquire(maxDeviceConnections + 1, func() {}); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryDisconnectCancelsWithoutReleasingLease(t *testing.T) {
	var registry connectionRegistry
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := registry.acquire(1, cancel); err != nil {
		t.Fatal(err)
	}
	registry.disconnect(1)
	registry.disconnect(1)
	if ctx.Err() == nil {
		t.Fatal("disconnect did not cancel active connection")
	}
	if err := registry.acquire(1, func() {}); err == nil {
		t.Fatal("revocation released a connection before cleanup")
	}
	registry.release(1)
	if err := registry.acquire(1, func() {}); err != nil {
		t.Fatal(err)
	}
}
