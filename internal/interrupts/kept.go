package interrupts

import "sync"

// Kept is a Held that any goroutine may Keep or Let, any number of times. Once
// let go it's never held again, so a Keep racing a Let can't leave it held. A
// nil Holder is Process.
type Kept struct {
	Holder Holder
	mu     sync.Mutex
	held   *Held
	let    bool
}

func (k *Kept) Keep(told func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.held == nil && !k.let {
		k.held = Hold(k.Holder)
		k.held.Watch(told)
	}
}

// Let reports whether an interrupt was caught, and false if nothing was held.
func (k *Kept) Let() bool {
	k.mu.Lock()
	held := k.held
	k.held, k.let = nil, true
	k.mu.Unlock()
	return held != nil && held.End()
}
