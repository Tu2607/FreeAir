package capture

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework CoreGraphics -framework CoreMedia -framework CoreVideo -framework IOKit -framework ScreenCaptureKit -framework VideoToolbox
#include "capture_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"
)

func init() {
	if C.FAEventCaptured != eventCaptured || C.FAEventRefresh != eventRefresh || C.FAEventEncoded != eventEncoded ||
		C.FAActionNone != actionNone || C.FAActionSubmit != actionSubmit || C.FAActionSubmitIDR != actionSubmitIDR ||
		C.FAStatusDropped != statusDropped || C.FAStatusNoData != statusNoData || C.FAStatusTooLarge != statusTooLarge {
		panic("capture: capture_darwin.h constants do not match the Go constants")
	}
}

// registry maps bridge handles to capturers. Unlike cgo.Handle, a lookup
// after Close returns nil instead of panicking.
var registry = struct {
	sync.Mutex
	next uintptr
	m    map[uintptr]*Capturer
}{m: make(map[uintptr]*Capturer)}

func register(c *Capturer) uintptr {
	registry.Lock()
	defer registry.Unlock()
	registry.next++
	registry.m[registry.next] = c
	return registry.next
}

func lookup(id C.uintptr_t) *Capturer {
	registry.Lock()
	defer registry.Unlock()
	return registry.m[uintptr(id)]
}

func unregister(id uintptr) {
	registry.Lock()
	defer registry.Unlock()
	delete(registry.m, id)
}

func checkAccess() error {
	if C.faCheckAccess() == 0 {
		return errors.New("capture: Screen Recording permission is required. Allow it for the terminal that runs FreeAir in " +
			"System Settings > Privacy & Security > Screen & System Audio Recording, then restart the terminal")
	}
	return nil
}

// Displays lists the capturable displays with the main display first.
func Displays() ([]Display, error) { return displays(maxListWait, nil) }

// ScreenLocked reports whether the login session is locked, not on the screen or
// in an unknown state.
func ScreenLocked() bool { return C.faScreenLocked() != 0 }

// displays waits at most limit for macOS. If content is not nil it receives a
// reference to the lookup for faStart, to be freed with faReleaseContent.
func displays(limit time.Duration, content *unsafe.Pointer) ([]Display, error) {
	if err := checkAccess(); err != nil {
		return nil, err
	}
	var out [C.FAMaxDisplays]C.FADisplay
	var cerr [C.FAErrorLen]C.char
	n := int(C.faDisplays(C.int64_t(limit), &out[0], C.FAMaxDisplays, content, &cerr[0]))
	if n < 0 {
		return nil, fmt.Errorf("capture: %s", C.GoString(&cerr[0]))
	}
	if n == 0 {
		return nil, fmt.Errorf("%w; a Mac without a monitor needs a connected display or an HDMI dummy plug", ErrNoMainDisplay)
	}
	ds := make([]Display, n)
	for i := range ds {
		d := out[i]
		ds[i] = Display{Index: i, ID: uint32(d.id), Width: int(d.width), Height: int(d.height), Main: d.main != 0}
	}
	return ds, nil
}

// StartContext prepares the encoder and requests capture of the selected
// display. ctx bounds this setup only, and its deadline does not reset between
// steps. A native call that finishes after ctx has ended is cleaned up and
// reported as the context's error. Next reports asynchronous startup errors.
// Always Close a returned capturer.
func StartContext(ctx context.Context, o Options) (*Capturer, error) {
	var content unsafe.Pointer
	defer func() {
		if content != nil {
			C.faReleaseContent(content)
		}
	}()
	list := func(limit time.Duration) ([]Display, error) { return displays(limit, &content) }
	return start(ctx, o, list, func(d Display, w, h int, scale bool) (*Capturer, error) {
		n := &native{
			refreshFn: func(p unsafe.Pointer) { C.faRefresh(p) },
			stopFn:    func(p unsafe.Pointer) { C.faStop(p) },
		}
		c := newCapturer(w, h, n.refresh, nil)
		id := register(c)
		c.stop = func() {
			n.stop()
			unregister(id)
		}
		var scaled C.int32_t
		if scale {
			scaled = 1
		}
		var cerr [C.FAErrorLen]C.char
		p := C.faStart(C.uintptr_t(id), content, C.uint32_t(d.ID), C.int32_t(w), C.int32_t(h), scaled, C.int32_t(o.FPS), C.int32_t(o.BitrateMbps), &cerr[0])
		if p == nil {
			unregister(id)
			return nil, fmt.Errorf("capture: %s", C.GoString(&cerr[0]))
		}
		n.set(p)
		return c, nil
	})
}

//export faGoPace
func faGoPace(id C.uintptr_t, event C.int) C.int {
	c := lookup(id)
	if c == nil {
		return C.FAActionNone
	}
	return C.int(c.pace.handle(int(event)))
}

//export faGoEncoded
func faGoEncoded(id C.uintptr_t, status C.int, data *C.uint8_t, size C.size_t, nalLen C.int, params **C.uint8_t, sizes *C.size_t, count C.int, pts C.int64_t, key C.int, encodeMicros C.int64_t) {
	c := lookup(id)
	if c == nil {
		return
	}
	var sample []byte
	if data != nil && size > 0 {
		sample = unsafe.Slice((*byte)(unsafe.Pointer(data)), int(size))
	}
	var ps [][]byte
	if count > 0 {
		ptrs := unsafe.Slice(params, int(count))
		lens := unsafe.Slice(sizes, int(count))
		ps = make([][]byte, count)
		for i := range ps {
			ps[i] = unsafe.Slice((*byte)(unsafe.Pointer(ptrs[i])), int(lens[i]))
		}
	}
	c.deliver(int(status), sample, int(nalLen), ps, int64(pts), key != 0, time.Duration(encodeMicros)*time.Microsecond)
}

//export faGoStopped
func faGoStopped(id C.uintptr_t, message *C.char, displayLost C.int) {
	if c := lookup(id); c != nil {
		c.fail(stopError(C.GoString(message), displayLost != 0))
	}
}
