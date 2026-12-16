package capture

import (
	"sync"
	"unsafe"
)

// native guards the platform bridge pointer. Capture starts before Start
// stores the pointer, so a refresh requested in that window runs as soon as
// the pointer is set. Refreshes after stop are ignored.
type native struct {
	mu        sync.Mutex
	p         unsafe.Pointer
	pending   bool
	stopped   bool
	refreshFn func(unsafe.Pointer)
	stopFn    func(unsafe.Pointer)
}

func (n *native) set(p unsafe.Pointer) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopped {
		return
	}
	n.p = p
	if n.pending {
		n.pending = false
		n.refreshFn(p)
	}
}

func (n *native) refresh() {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.stopped:
	case n.p == nil:
		n.pending = true
	default:
		n.refreshFn(n.p)
	}
}

func (n *native) stop() {
	n.mu.Lock()
	p := n.p
	n.p, n.pending, n.stopped = nil, false, true
	n.mu.Unlock()
	if p != nil {
		n.stopFn(p)
	}
}
