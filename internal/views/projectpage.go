package views

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

type ProjectPage struct {
	ProjectRow
	WorthBy    WorthCharts
	ByModel    []VersionShare
	OnAccounts []AccountShare
	Sessions   []PeriodSession
	Unkept     UnkeptDays
}

type VersionShare struct {
	Version ledger.Version
	ModelShare
}

type AccountShare struct {
	Account string
	status.AccountName
	Worth
	// Nil where either worth is none.
	Share *float64
}

type PeriodSession struct {
	ListedSession
	// "" while it runs, or where it went on.
	EndedOn string
	// WentOn: it had requests after the period gone ended, so its figures are the
	// period's alone.
	WentOn bool
	// Set on Sessions' List only.
	ProjectName string
	Twinned     bool
	// 0 means status.IDShown.
	IDCells int
}

func (p *projectTally) page(row ProjectRow, in PeriodInput, unkept UnkeptDays) ProjectPage {
	v := versions{table: in.Prices, family: in.Family}
	page := ProjectPage{ProjectRow: row, ByModel: p.byModel(v), OnAccounts: p.onAccounts(in.Names), Unkept: unkept}
	page.WorthBy = worthCharts(in.Period, in.Now, in.WeekStarts, in.Began, p.days, &p.hours)
	page.Sessions = periodRows(p.sessions, in, nil)
	return page
}

func (p *projectTally) byModel(v versions) []VersionShare {
	shares := slices.DeleteFunc(sharesOf(p.models, p.worth.amount()), func(s ModelShare) bool {
		return s.Share == nil || prose.WholePercent(*s.Share) == 0
	})
	slices.SortStableFunc(shares, func(a, b ModelShare) int { return cmp.Compare(b.amount(), a.amount()) })
	named := v.named(shares)
	byModel := make([]VersionShare, len(shares))
	for i, s := range shares {
		byModel[i] = VersionShare{Version: named[i], ModelShare: s}
	}
	return byModel
}

func (p *projectTally) onAccounts(names status.Namer) []AccountShare {
	var named Worth
	for _, w := range p.accounts {
		named.add(w)
	}
	on := make([]AccountShare, 0, len(p.accounts))
	for id, w := range p.accounts {
		on = append(on, AccountShare{Account: id, AccountName: namedOf(names, id), Worth: w, Share: shareOf(w, named.amount())})
	}
	slices.SortFunc(on, func(a, b AccountShare) int {
		return cmp.Or(cmp.Compare(b.amount(), a.amount()), strings.Compare(a.Account, b.Account))
	})
	return on
}

func periodRows(sessions map[string]*sessionTally, in PeriodInput, projects map[string]string) []PeriodSession {
	list := in.listed()
	listed := make(map[string]ListedSession, len(list.Sessions))
	for _, s := range list.Sessions {
		listed[s.Session] = s
	}
	price := pricing{prices: in.Prices, date: dayfile.DateOf(in.Now)}
	rows := make([]PeriodSession, 0, len(sessions))
	for _, st := range sessions {
		s, ok := listed[st.id]
		if ok {
			s.Requests, s.Worth = st.requests, st.worth
			s.Started = earliestKnown(s.Started, st.firstRequest)
		} else {
			s = st.listedEnded(price, in.Projects)
		}
		row := PeriodSession{ListedSession: s.named(in.Names), WentOn: st.wentOn, ProjectName: projects[st.id]}
		if !row.Leads() {
			row.EndedOn = dayfile.DateOf(cmp.Or(s.Ended, in.Now))
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, inPeriodOrder)
	toldApart(rows)
	return rows
}

func (s PeriodSession) Leads() bool {
	return s.Running || s.WentOn
}

func inPeriodOrder(a, b PeriodSession) int {
	switch {
	case a.Leads() != b.Leads():
		if a.Leads() {
			return -1
		}
		return 1
	case a.Leads():
		return byStart(a.ListedSession, b.ListedSession)
	}
	return cmp.Or(strings.Compare(b.EndedOn, a.EndedOn), inListOrder(a.ListedSession, b.ListedSession))
}

func earliestKnown(a, b time.Time) time.Time {
	switch {
	case a.IsZero():
		return b
	case b.IsZero():
		return a
	}
	return score.Earlier(a, b)
}

func (st *sessionTally) listedEnded(price pricing, projects status.Projects) ListedSession {
	ended := cmp.Or(st.lastRequest, st.lastLine)
	s := ListedSession{
		Session: st.id, Dir: st.dir, Project: projects.Of(st.project, st.dir), Name: st.name, Requests: st.requests, Worth: st.worth,
		Started: st.firstRequest, Ended: ended, Activity: Activity{Doing: Ended, Since: ended, LastSeen: ended},
	}
	s.Account, s.Model = st.naming.names(nil)
	if m := movedOnto(st.moves, s.Model, s.Account, func(m *dayMove) (string, string) { return m.model, m.to }); m != nil {
		s.broughtBy(m.brought(price))
	} else {
		s.broughtBy(nil, RoutingSaid{})
	}
	return s
}

func (m dayMove) brought(price pricing) (*Move, RoutingSaid) {
	var cost *ledger.Picodollars
	if m.rewrite != nil {
		if w, priced := price.prices.SummedSpent(*m.rewrite, price.date); priced && len(w.Unpriced) == 0 {
			cost = &w.Cost
		}
	}
	moved := &Move{At: m.at, From: m.from, Reason: m.reason, Cost: cost}
	return moved, movedRouting(m.tried, m.reason, status.Facts{From: m.from, To: m.to}, cost, m.rewrite != nil)
}
