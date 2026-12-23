package dashboard

import "slices"

// The zero Traffic is a watch without the request stream: nothing travels.
type Traffic struct {
	// Every model's requests of a session on an account travel the one cord.
	Calls map[Plug]Call
	Loose []Loose
}

type Plug struct {
	Session, Account string
}

func (t Traffic) On(session, account string) Call {
	return t.Calls[Plug{Session: session, Account: account}]
}

func (t Traffic) moves() bool {
	for _, c := range t.Calls {
		if c.Pulsing || c.Doing == Streaming {
			return true
		}
	}
	return len(t.Loose) > 0
}

func (t Traffic) hangs(p Plug) bool {
	return slices.ContainsFunc(t.Loose, func(l Loose) bool { return l.Session == p.Session && l.From == p.Account })
}

type Doing int

const (
	Asking Doing = iota + 1
	Streaming
	Answered
	Refused
	Throttled
)

func (d Doing) Busier(e Doing) bool {
	return d.rank() > e.rank()
}

func (d Doing) rank() int {
	switch d {
	case Streaming:
		return 5
	case Asking:
		return 4
	case Throttled:
		return 3
	case Refused:
		return 2
	case Answered:
		return 1
	}
	return 0
}

type Call struct {
	Doing   Doing
	Pulse   Pulse
	Pulsing bool
	// Shimmer counts steps, each moving the lit cells one toward the call.
	Shimmer int
}

type Pulse struct {
	// Along runs from 0 to 1. Back travels from the jack to the call.
	Along     float64
	Back, Red bool
}

type Loose struct {
	Session, From string
	// Fade runs from 0, just let go, to 1, gone.
	Fade float64
}
