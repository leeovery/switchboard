package views

import (
	"fmt"
	"maps"
	"slices"
	"unique"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// storedPointing is a page's points as stored, sealed at the end of the day.
// Answers held of days the session made no request on are left out: they'd
// count only after a line that stops the state standing.
type storedPointing struct {
	Days   []string                      `json:"d,omitempty"`
	Done   map[string]map[string]float64 `json:"dn,omitempty"`
	Run    *storedRun                    `json:"r,omitempty"`
	Held   map[string][]storedAnswer     `json:"h,omitempty"`
	Folded map[string]int                `json:"f,omitempty"`
}

type storedRun struct {
	First    string                   `json:"f,omitempty"`
	Last     string                   `json:"l,omitempty"`
	Through  storedInstant            `json:"t,omitzero"`
	Accounts map[string]storedAccount `json:"a,omitempty"`
}

type storedAccount struct {
	Windows map[string]storedShare `json:"w,omitempty"`
	Ours    []string               `json:"o,omitempty"`
}

type storedShare struct {
	Climb   *ledger.Climb `json:"c,omitempty"`
	Shared  bool          `json:"s,omitzero"`
	Models  []string      `json:"m,omitempty"`
	Pending storedEnded   `json:"p,omitzero"`
	Share   float64       `json:"sh,omitzero"`
}

type storedEnded struct {
	All  int64 `json:"a,omitzero"`
	Ours int64 `json:"o,omitzero"`
}

type storedAnswer struct {
	storedFlight
	Read    storedInstant       `json:"rd,omitzero"`
	Account string              `json:"ac,omitempty"`
	Model   string              `json:"m,omitempty"`
	Tokens  int64               `json:"tk,omitzero"`
	Ours    bool                `json:"o,omitzero"`
	Windows []claude.KeptWindow `json:"w,omitempty"`
}

func (p *pointing) stored() storedPointing {
	st := storedPointing{Days: p.days, Done: p.done, Held: make(map[string][]storedAnswer), Folded: p.folded}
	if p.run != nil {
		run := p.run.stored()
		st.Run = &run
	}
	for date, held := range p.held {
		if !p.isDay(date) {
			continue
		}
		for _, a := range held.all() {
			st.Held[date] = append(st.Held[date], a.stored())
		}
	}
	return st
}

// restored works the sums and points out again, as they aren't stored.
func (st *storedPointing) restored() (*pointing, error) {
	if err := datesInOrder(st.Days); err != nil {
		return nil, fmt.Errorf("restore a page's points: %w", err)
	}
	p := &pointing{days: st.Days, done: st.Done, held: make(map[string]answersHeld, len(st.Held)), folded: make(map[string]int, len(st.Folded))}
	maps.Copy(p.folded, st.Folded)
	if st.Run != nil {
		run, err := st.Run.restored()
		if err != nil {
			return nil, fmt.Errorf("restore a page's points: %w", err)
		}
		p.run = run
	}
	for date, stored := range st.Held {
		answers := make([]answered, len(stored))
		for i := range stored {
			answers[i] = stored[i].restored()
		}
		p.held[date] = heldOf(answers)
	}
	p.points = p.worked()
	return p, nil
}

func datesInOrder(dates []string) error {
	for i, date := range dates {
		if _, _, ok := dayfile.Day(date); !ok {
			return fmt.Errorf("%q: not a date", date)
		}
		if i > 0 && dates[i-1] >= date {
			return fmt.Errorf("%s after %s: not in order, each once", date, dates[i-1])
		}
	}
	return nil
}

func (r *runShares) stored() storedRun {
	st := storedRun{First: r.first, Last: r.last, Through: r.through.stored(), Accounts: make(map[string]storedAccount, len(r.accounts))}
	for account, a := range r.accounts {
		st.Accounts[account] = a.stored()
	}
	return st
}

func (st *storedRun) restored() (*runShares, error) {
	r := &runShares{first: st.First, last: st.Last, through: st.Through.instant(), accounts: make(map[string]*accountShares, len(st.Accounts))}
	for account, stored := range st.Accounts {
		a, err := stored.restored()
		if err != nil {
			return nil, fmt.Errorf("the run of %s to %s, account %s: %w", st.First, st.Last, account, err)
		}
		r.accounts[account] = a
	}
	return r, nil
}

func (a *accountShares) stored() storedAccount {
	st := storedAccount{Windows: make(map[string]storedShare, len(a.windows)), Ours: namesOf(a.ours)}
	for key, w := range a.windows {
		st.Windows[key] = storedShare{
			Climb: w.climb, Shared: w.shared, Models: namesOf(w.models), Pending: storedEnded{All: w.pending.all, Ours: w.pending.ours}, Share: w.share,
		}
	}
	return st
}

func (st *storedAccount) restored() (*accountShares, error) {
	a := &accountShares{windows: make(map[string]*windowShare, len(st.Windows)), ours: modelsNamed(st.Ours)}
	for key, w := range st.Windows {
		if w.Climb == nil {
			return nil, fmt.Errorf("window %s: no climb", key)
		}
		a.windows[key] = &windowShare{
			climb: w.Climb, shared: w.Shared, models: modelsNamed(w.Models), pending: tokensEnded{all: w.Pending.All, ours: w.Pending.Ours}, share: w.Share,
		}
	}
	return a, nil
}

func namesOf(models map[unique.Handle[string]]bool) []string {
	names := make([]string, 0, len(models))
	for m := range models {
		names = append(names, m.Value())
	}
	slices.Sort(names)
	return names
}

func modelsNamed(names []string) map[unique.Handle[string]]bool {
	models := make(map[unique.Handle[string]]bool, len(names))
	for _, name := range names {
		models[unique.Make(name)] = true
	}
	return models
}

func (a *answered) stored() storedAnswer {
	return storedAnswer{
		storedFlight: a.flight.stored(), Read: a.read.stored(), Account: a.account.Value(), Model: a.model.Value(), Tokens: a.tokens, Ours: a.ours,
		Windows: a.windows,
	}
}

func (st *storedAnswer) restored() answered {
	a := answered{
		flight: st.flight(), read: st.Read.instant(), account: unique.Make(st.Account), model: unique.Make(st.Model), tokens: st.Tokens, ours: st.Ours,
		windows: st.Windows,
	}
	a.sum = a.summed()
	return a
}
