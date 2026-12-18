// Package registry guards instance-local, startup-only registrations.
package registry

import "sync/atomic"

// Wiring is open at zero value. Register during single-threaded assembly only.
// A service may be copied after Freeze, sharing the immutable registrations.
type Wiring struct{ state uint32 }

const (
	open uint32 = iota
	registering
	frozen
)

func (w *Wiring) Register(add func()) {
	if !atomic.CompareAndSwapUint32(&w.state, open, registering) {
		panic("hosting: registration after startup or during another registration")
	}
	defer atomic.StoreUint32(&w.state, open)
	add()
}

// Freeze is idempotent. A race between registration and serving is a wiring bug.
func (w *Wiring) Freeze() {
	if atomic.LoadUint32(&w.state) == frozen {
		return
	}
	if !atomic.CompareAndSwapUint32(&w.state, open, frozen) && atomic.LoadUint32(&w.state) != frozen {
		panic("hosting: registration during startup")
	}
}
