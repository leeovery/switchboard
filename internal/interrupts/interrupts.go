// Package interrupts holds SIGINT, SIGTERM and SIGHUP through work that must
// finish once begun. It holds SIGPIPE too, so a write to a reader that's gone
// fails rather than ending the process.
package interrupts

import (
	"os"
	"os/signal"
	"slices"
	"syscall"
)

var signals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE}

// A Holder sends each signal to caught, in place of its usual effect, until
// release is called.
type Holder func(caught chan<- os.Signal) (release func())

func Process(caught chan<- os.Signal) (release func()) {
	return hold(caught, signal.Ignored, signal.Notify, signal.Stop)
}

// An ignored signal is left ignored: holding it would have it handled from then
// on, as with nohup's SIGHUP.
func hold(caught chan<- os.Signal, ignored func(os.Signal) bool, notify func(chan<- os.Signal, ...os.Signal), stop func(chan<- os.Signal)) (release func()) {
	held := slices.DeleteFunc(slices.Clone(signals), ignored)
	if len(held) == 0 {
		// Notify with no signals would relay every signal.
		return func() {}
	}
	notify(caught, held...)
	return func() { stop(caught) }
}

type Held struct {
	signals chan os.Signal
	release func()
	stop    chan struct{}
	watched chan struct{}
	got     bool
}

// holder nil means Process.
func Hold(holder Holder) *Held {
	// os/signal drops a signal if the channel is full: room for a SIGPIPE or two
	// beside an interrupt.
	h := &Held{signals: make(chan os.Signal, 4), stop: make(chan struct{})}
	if holder == nil {
		holder = Process
	}
	h.release = holder(h.signals)
	return h
}

// Caught takes what waits. Don't call it while a Watch runs.
func (h *Held) Caught() bool {
	for {
		select {
		case sig := <-h.signals:
			if interrupt(sig) {
				return true
			}
		default:
			return false
		}
	}
}

// Watch calls told, if not nil, from another goroutine, for the first interrupt
// only.
func (h *Held) Watch(told func()) {
	h.watched = make(chan struct{})
	tell := func() {
		h.got = true
		if told != nil {
			told()
		}
	}
	go func() {
		defer close(h.watched)
		for {
			select {
			case sig := <-h.signals:
				if !interrupt(sig) {
					continue
				}
				tell()
				return
			case <-h.stop:
				if h.Caught() {
					tell()
				}
				return
			}
		}
	}()
}

// Caught is read after release, so an interrupt arriving meanwhile still
// counts.
func (h *Held) End() bool {
	close(h.stop)
	if h.watched != nil {
		<-h.watched
	}
	h.release()
	return h.got || h.Caught()
}

func interrupt(sig os.Signal) bool {
	return sig != syscall.SIGPIPE
}
