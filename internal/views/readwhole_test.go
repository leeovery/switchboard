package views_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type restNoted struct {
	fakeLedger
	asked map[string]ledger.Rest
}

func (l restNoted) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return l.noted(l.fakeLedger.Sessions(in, ids, rest, take), rest)
}

func (l restNoted) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return l.noted(l.fakeLedger.SessionsOf(in, ids, rest, take), rest)
}

func (l restNoted) noted(read map[string]ledger.SessionFrom, rest func(string) ledger.Rest) map[string]ledger.SessionFrom {
	for id := range read {
		l.asked[id] = restOf(rest, id)
	}
	return read
}

func restOf(rest func(string) ledger.Rest, id string) ledger.Rest {
	if rest == nil {
		return ledger.RestOnState
	}
	return rest(id)
}

func TestReadsOfSessionsRestThePageOnItsBaseAndReadWholeThoseTheStoreCantPlace(t *testing.T) {
	lines := []ledger.Line{sessionAsked("o1", older, "work", "new", october(4, 22, 0)), sessionAsked("e1", early, "work", "new", local(12, 0, 0))}
	behind := sessionAsked("e2", early, "work", "sticky", now.Add(-2*time.Hour))
	onState, onPage, whole := ledger.RestOnState, ledger.RestOnPage, ledger.RestWhole
	tests := []struct {
		name string
		read func(l restNoted)
		want map[string]ledger.Rest
	}{
		{name: "the store, for the List", read: func(l restNoted) { listHeld(l, nil, now) }, want: map[string]ledger.Rest{early: onState}},
		{name: "the store, for the List and a session's page", read: func(l restNoted) {
			views.HoldSessions(ledger.Pricing).Fed(l, views.Taken{}, views.SessionsWanted{List: true, Page: older}, now)
		}, want: map[string]ledger.Rest{early: onState, older: onPage}},
		{name: "the store, of a line behind its session's horizon", read: func(l restNoted) {
			fedList(listHeld(l.fakeLedger, nil, now), l, nil, now, behind)
		}, want: map[string]ledger.Rest{early: whole}},
		{name: "the store, of a line behind the horizon of the session whose page is open", read: func(l restNoted) {
			paged := views.SessionsWanted{List: true, Page: early}
			held, _ := views.HoldSessions(ledger.Pricing).Fed(l.fakeLedger, views.Taken{}, paged, now)
			held.Fed(l, views.Took(heldOf(behind), nil), paged, now)
		}, want: map[string]ledger.Rest{early: whole}},
		{name: "a page's sessions", read: func(l restNoted) { views.ReadSessions(l, nil, now, older) }, want: map[string]ledger.Rest{early: onState, older: onPage}},
		{name: "a page's sessions, one named by as much of its id as is unique", read: func(l restNoted) {
			views.ReadSessions(l, []status.Session{{ID: older}}, now, early[:11])
		}, want: map[string]ledger.Rest{early: onPage, older: onState}},
		{name: "a page's session alone", read: func(l restNoted) { views.ReadSession(l, now, older) }, want: map[string]ledger.Rest{older: onPage}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := restNoted{fakeLedger: sessionsLedger(lines, now), asked: make(map[string]ledger.Rest)}

			tt.read(l)

			if !reflect.DeepEqual(l.asked, tt.want) {
				t.Errorf("the read gave the sessions %v, each with what it asked it to rest on; want %v", l.asked, tt.want)
			}
		})
	}
}

type unrestorable struct {
	restNoted
}

func (l unrestorable) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return unrestorableUnless(l.restNoted.Sessions(in, ids, rest, take), rest)
}

func (l unrestorable) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	return unrestorableUnless(l.restNoted.SessionsOf(in, ids, rest, take), rest)
}

func unrestorableUnless(read map[string]ledger.SessionFrom, rest func(string) ledger.Rest) map[string]ledger.SessionFrom {
	based := maps.Clone(read)
	for id := range based {
		if restOf(rest, id) != ledger.RestWhole {
			based[id] = ledger.SessionFrom{Base: &ledger.SessionBase{Date: "2026-10-06", State: json.RawMessage(`{"d":`)}}
		}
	}
	return based
}

func TestTheStoreReadsWholeASessionWhoseStateWontRestore(t *testing.T) {
	lines := []ledger.Line{
		sessionAsked("o1", older, "work", "new", october(6, 22, 0)), sessionAsked("o2", older, "work", "sticky", local(9, 0, 0)),
		sessionAsked("e1", early, "work", "new", local(12, 0, 0)),
	}
	l := unrestorable{restNoted{fakeLedger: sessionsLedger(lines, now), asked: make(map[string]ledger.Rest)}}

	got := listHeld(l, nil, now).List(views.ListLive{Now: now})

	if want := listHeld(sessionsLedger(lines, now), nil, now).List(views.ListLive{Now: now}); !reflect.DeepEqual(got, want) {
		t.Errorf("the List held is\n%+v\nwant, as every line read\n%+v", got, want)
	}
	if want := map[string]ledger.Rest{older: ledger.RestWhole, early: ledger.RestWhole}; !reflect.DeepEqual(l.asked, want) {
		t.Errorf("the read last gave the sessions %v, each with what it asked it to rest on; want %v", l.asked, want)
	}
}
