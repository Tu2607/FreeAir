package capture

import (
	"testing"
	"unsafe"
)

func TestNativeRefreshBeforeSet(t *testing.T) {
	var refreshes, stops int
	bridge := unsafe.Pointer(new(byte))
	n := &native{
		refreshFn: func(p unsafe.Pointer) {
			if p != bridge {
				t.Fatal("refresh with the wrong pointer")
			}
			refreshes++
		},
		stopFn: func(unsafe.Pointer) { stops++ },
	}
	n.refresh()
	n.refresh() // coalesces with the first
	if refreshes != 0 {
		t.Fatal("refresh ran without a bridge")
	}
	n.set(bridge)
	if refreshes != 1 {
		t.Fatalf("early refreshes ran %d times, want 1", refreshes)
	}
	n.refresh()
	if refreshes != 2 {
		t.Fatal("refresh after set did not run")
	}
	n.stop()
	n.stop()
	n.refresh()
	if stops != 1 || refreshes != 2 {
		t.Fatalf("stops %d refreshes %d after stop", stops, refreshes)
	}
}

func TestNativeStopBeforeSet(t *testing.T) {
	var calls int
	n := &native{refreshFn: func(unsafe.Pointer) { calls++ }, stopFn: func(unsafe.Pointer) { calls++ }}
	n.refresh()
	n.stop()
	n.set(unsafe.Pointer(new(byte)))
	n.refresh()
	if calls != 0 {
		t.Fatalf("%d bridge calls after stop", calls)
	}
}
