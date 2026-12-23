package views

import (
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// DigestVersion is the version of a session's state and page part in a day's
// digest. Bump it when a session is stored, told or tallied otherwise: its
// sessions are then read whole from their lines.
const DigestVersion = 4

// storedSession is a session sealed at the start of the day after its own, with
// no request open. Nothing priced is stored. Page is raw, so a reader of the
// story alone decodes none of it. Keys are short and zeros left out.
type storedSession struct {
	Date   string          `json:"d"`
	Story  storedStory     `json:"s"`
	Counts map[string]int  `json:"c,omitempty"`
	Page   json.RawMessage `json:"p,omitempty"`
}

type storedStory struct {
	Begun      bool                     `json:"b,omitzero"`
	First      storedFlight             `json:"f,omitzero"`
	Last       storedFlight             `json:"l,omitzero"`
	Main       storedSighting           `json:"mn,omitzero"`
	Latest     storedSighting           `json:"lt,omitzero"`
	Dir        string                   `json:"d,omitempty"`
	Project    string                   `json:"pj,omitempty"`
	Name       string                   `json:"nm,omitempty"`
	Used       *storedRequest           `json:"u,omitempty"`
	UsedMain   *storedRequest           `json:"um,omitempty"`
	Classed    bool                     `json:"c,omitzero"`
	Moves      []storedMove             `json:"mv,omitempty"`
	Ends       map[string]storedInstant `json:"e,omitempty"`
	LivesNanos map[string]int64         `json:"lv,omitempty"`
}

type storedSighting struct {
	Model   string        `json:"m,omitempty"`
	Account string        `json:"a,omitempty"`
	At      storedInstant `json:"t,omitzero"`
}

// Cost isn't stored: it's worked out again.
type storedMove struct {
	By      storedFlight   `json:"b,omitzero"`
	Tried   []storedTried  `json:"t,omitzero"`
	Model   string         `json:"m,omitempty"`
	From    string         `json:"f,omitempty"`
	To      string         `json:"to,omitempty"`
	Reason  string         `json:"r,omitempty"`
	Settled bool           `json:"s,omitzero"`
	Written int            `json:"w,omitzero"`
	Rewrote *storedRequest `json:"rw,omitempty"`
}

func (s *heldSession) stored() (storedSession, error) {
	day := s.day()
	switch end := endOfDay(day); {
	case s.horizon != end:
		return storedSession{}, fmt.Errorf("store a session of %s: sealed at %v, not at the day's end, %v", day.Date, s.horizon.time(), end.time())
	case len(s.open) > 0:
		return storedSession{}, fmt.Errorf("store a session of %s: %d of its requests open", day.Date, len(s.open))
	}
	return storedSession{Date: day.Date, Story: s.sealed.stored(), Counts: maps.Clone(s.counts), Page: s.page.put()}, nil
}

func (st *storedSession) put() (json.RawMessage, error) {
	data, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("put the state of a session of %s: %w", st.Date, err)
	}
	return data, nil
}

// pageRead is how much of its page a session read from its state holds.
type pageRead uint8

const (
	pageNone pageRead = iota
	// pageToFold holds all but the times, as a fold resting on it needs only
	// their count, and the ledger reads none for it.
	pageToFold
	pageWhole
)

// The lines given are those after the digest's day, so a state of another day
// is refused: some lines would be missed or taken twice.
func restoredFrom(from ledger.SessionFrom, prices ledger.Table, day LedgerDay, page pageRead) (*heldSession, error) {
	base := from.Base
	var st storedSession
	if err := json.Unmarshal(base.State, &st); err != nil {
		return nil, fmt.Errorf("read the state of a session in the digest of %s: %w", base.Date, err)
	}
	if st.Date != base.Date {
		return nil, fmt.Errorf("read the state of a session in the digest of %s: a state of %q", base.Date, st.Date)
	}
	if page == pageNone {
		return st.restored(prices, day)
	}
	return st.restoredPaged(prices, day, from.Parts, page == pageWhole)
}

func endOfDay(d LedgerDay) instant {
	return instantOf(dayfile.DayStart(d.Start, 1))
}

// restored holds no open request or flight, so a line of a request given again
// has the session read whole. A day before yesterday, read again whole, is
// placed by its count.
func (st *storedSession) restored(prices ledger.Table, day LedgerDay) (*heldSession, error) {
	start, _, ok := dayfile.Day(st.Date)
	switch {
	case !ok:
		return nil, fmt.Errorf("restore a session of %q: not a date", st.Date)
	case day.Date <= st.Date:
		return nil, fmt.Errorf("restore a session of %s on %s: not a later day", st.Date, day.Date)
	}
	own := LedgerDay{Start: start, Date: st.Date}
	sealed := st.Story.restored(prices, own)
	counts := make(map[string]int, len(st.Counts))
	maps.Copy(counts, st.Counts)
	s := &heldSession{horizon: endOfDay(own), sealed: sealed, story: sealed, flights: make(map[string]heldFlights), counts: counts}
	if sealed.begun {
		// Empty, not nil, as sealedAt leaves it. A read of no request holds nil.
		s.open = []heldRequest{}
	}
	return s.on(day, prices), nil
}

func (s *story) stored() storedStory {
	st := storedStory{
		Begun: s.begun, First: s.first.stored(), Last: s.last.stored(), Main: s.naming.main.stored(), Latest: s.naming.latest.stored(),
		Dir: s.dir, Project: s.project, Name: s.name, Used: storedUsed(&s.used), UsedMain: storedUsed(&s.usedMain), Classed: s.classed,
		Ends: make(map[string]storedInstant, len(s.ends)), LivesNanos: make(map[string]int64, len(s.lives)),
	}
	for i := range s.moves {
		st.Moves = append(st.Moves, s.moves[i].stored())
	}
	for thread, end := range s.ends {
		st.Ends[thread] = instantOf(end).stored()
	}
	for thread, life := range s.lives {
		st.LivesNanos[thread] = int64(life)
	}
	return st
}

func (st *storedStory) restored(prices ledger.Table, d LedgerDay) *story {
	s := newStory(prices, d)
	s.begun, s.first, s.last = st.Begun, st.First.flight(), st.Last.flight()
	s.naming = naming{main: st.Main.sighting(), latest: st.Latest.sighting()}
	s.sessionPlace = sessionPlace{dir: st.Dir, project: st.Project, name: st.Name}
	s.used, s.usedMain, s.classed = usedOf(st.Used), usedOf(st.UsedMain), st.Classed
	for i := range st.Moves {
		m := st.Moves[i].restored()
		if m.rewrote != nil {
			m.cost = s.rewriteCost(&m)
		}
		s.moves = append(s.moves, m)
	}
	for thread, end := range st.Ends {
		s.ends[thread] = end.instant().time()
	}
	for thread, life := range st.LivesNanos {
		s.lives[thread] = time.Duration(life)
	}
	return s
}

func storedUsed(r *heldRequest) *storedRequest {
	if !r.metered() {
		return nil
	}
	stored := r.stored()
	return &stored
}

func usedOf(stored *storedRequest) heldRequest {
	if stored == nil {
		return heldRequest{}
	}
	return stored.restored()
}

func (s sighting) stored() storedSighting {
	return storedSighting{Model: s.model, Account: s.account, At: instantOf(s.at).stored()}
}

func (st storedSighting) sighting() sighting {
	return sighting{model: st.Model, account: st.Account, at: st.At.instant().time()}
}

func (m *move) stored() storedMove {
	st := storedMove{
		By: m.by.stored(), Tried: storedTriedOf(m.tried), Model: m.model, From: m.from, To: m.to, Reason: m.reason, Settled: m.settled, Written: m.written,
	}
	if m.rewrote != nil {
		rewrote := m.rewrote.stored()
		st.Rewrote = &rewrote
	}
	return st
}

func (st *storedMove) restored() move {
	m := move{by: st.By.flight(), tried: triedOf(st.Tried), model: st.Model, from: st.From, to: st.To, reason: st.Reason, settled: st.Settled, written: st.Written}
	m.at = m.by.arrived()
	if st.Rewrote != nil {
		rewrote := st.Rewrote.restored()
		m.rewrote = &rewrote
	}
	return m
}
