package devicehttp

import "testing"

func TestDeviceTraceStoreLimitsAndIsolation(t *testing.T) {
	var store deviceTraceStore
	for turn := uint64(1); turn <= maxTracesPerDevice+2; turn++ {
		store.add(DeviceTrace{DeviceID: 1, Turn: turn})
	}
	store.add(DeviceTrace{DeviceID: 2, Turn: 1})
	got := store.list(1)
	if len(got) != maxTracesPerDevice || got[0].Turn != maxTracesPerDevice+2 {
		t.Fatalf("unexpected recent traces: %v", got)
	}
	if other := store.list(2); len(other) != 1 || other[0].DeviceID != 2 {
		t.Fatal("device traces are not isolated")
	}
	for id := int64(3); id < maxStoredDeviceTraces+10; id++ {
		store.add(DeviceTrace{DeviceID: id})
	}
	if len(store.recent) != maxStoredDeviceTraces || len(store.list(1)) != 0 {
		t.Fatal("global trace retention was not bounded")
	}
}
