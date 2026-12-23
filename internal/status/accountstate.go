package status

import "github.com/leeovery/switchboard/internal/prose"

type AccountState int

// Counted and shown in this order.
const (
	// With room, idle, or held back from some models' requests only.
	StateOpen AccountState = iota + 1
	StatePressure
	// Set even if a pin spends the cap.
	StateAtCap
	StateLimit
	StateRefused
	StateLapsed
	StateNotRead
)

func (s AccountState) Word() string {
	switch s {
	case StateOpen:
		return "open"
	case StatePressure:
		return "pressure"
	case StateAtCap:
		return "at cap"
	case StateLimit:
		return "limit"
	case StateRefused:
		return prose.TokenRefusedShort
	case StateLapsed:
		return prose.SubscriptionLapsedShort
	case StateNotRead:
		return "not read"
	}
	return ""
}

func (s AccountState) Means() string {
	switch s {
	case StateOpen:
		return "new sessions can go to it, though a limit, a refusal or its cap in a model's own window may hold back some models"
	case StatePressure:
		return "at its recent rate, it runs out before its window resets"
	case StateAtCap:
		return "at its cap, where its reserve starts: the router passes it over, unless a pin spends it"
	case StateLimit:
		return "a limit holds it back from every request"
	case StateRefused:
		return "its token was refused"
	case StateLapsed:
		return "its subscription has ended: the API refuses its login"
	case StateNotRead:
		return "its usage isn't read: it has no usable token, or its usage couldn't be read or hasn't been yet"
	}
	return ""
}

func (s AccountState) Glyph() string {
	switch s {
	case StateLimit, StateRefused, StateLapsed:
		return "■"
	case StateNotRead:
		return "○"
	}
	return "●"
}

func (k RoutingKind) State() AccountState {
	switch k {
	case RoutingOpen, RoutingNext, RoutingIdle, RoutingModelLimited, RoutingModelRefused, RoutingModelCapped:
		return StateOpen
	case RoutingPressed:
		return StatePressure
	case RoutingCapped, RoutingCappedPinned:
		return StateAtCap
	case RoutingLimited:
		return StateLimit
	case RoutingRefused:
		return StateRefused
	case RoutingLapsed:
		return StateLapsed
	case RoutingTokenless, RoutingUnread, RoutingUnreadable:
		return StateNotRead
	}
	return 0
}

type StateCount struct {
	State AccountState
	N     int
}

type StateCounts []StateCount

func CountStates(accounts []AccountNow) StateCounts {
	states := make([]AccountState, len(accounts))
	for i, a := range accounts {
		states[i] = a.Routing.Kind.State()
	}
	return counted(states)
}

func (m Moment) StateInAWord(id string) AccountState {
	if a, ok := m.Account(id); ok {
		return a.Routing.Kind.State()
	}
	return StateNotRead
}

func (m Moment) CountStatesOf(ids []string) StateCounts {
	states := make([]AccountState, len(ids))
	for i, id := range ids {
		states[i] = m.StateInAWord(id)
	}
	return counted(states)
}

func counted(states []AccountState) StateCounts {
	var n [StateNotRead + 1]int
	for _, s := range states {
		n[s]++
	}
	var counts StateCounts
	for s := StateOpen; s <= StateNotRead; s++ {
		if n[s] > 0 {
			counts = append(counts, StateCount{State: s, N: n[s]})
		}
	}
	return counts
}

func (c StateCounts) OpenOf() (open, of int) {
	for _, sc := range c {
		if sc.State == StateOpen || sc.State == StatePressure {
			open += sc.N
		}
		of += sc.N
	}
	return open, of
}
