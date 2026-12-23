package interrupts

var Signals = signals

var HoldSignals = hold

func (h *Held) WatchEnded() <-chan struct{} {
	return h.watched
}
