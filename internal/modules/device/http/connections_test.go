package devicehttp

import (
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
			if registry.acquire(1) == nil {
				accepted.Add(1)
			}
		})
	}
	workers.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("concurrent connections accepted: %d", accepted.Load())
	}
	registry.release(1)
	if err := registry.acquire(1); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionRegistryBoundedCapacity(t *testing.T) {
	var registry connectionRegistry
	for id := int64(1); id <= maxDeviceConnections; id++ {
		if err := registry.acquire(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.acquire(maxDeviceConnections + 1); err == nil {
		t.Fatal("connection capacity exceeded")
	}
	registry.release(1)
	if err := registry.acquire(maxDeviceConnections + 1); err != nil {
		t.Fatal(err)
	}
}
