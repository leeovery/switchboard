package dashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
)

func TestDetailAgreesWithTheViewsAtEachHardMoment(t *testing.T) {
	for _, hm := range statustest.HardMoments(claudeLike) {
		t.Run(hm.Name, func(t *testing.T) {
			d := drawnAt(t, hm.Doc, hm.Now)
			for _, a := range d.moment.Accounts {
				detail := detailAt(hm.Doc, hm.Now, a.ID)
				agree(t, a.ID+" stands", []viewSays{{"ROUTING", d.routingSays(a)}, {"Detail's head", headSays(detail)}})
				agree(t, a.ID+"'s state", []viewSays{{"ROUTING", d.routing.accounts[d.place(a)].standing.Kind.State().Glyph()}, {"Detail's list", listSays(detail, a)}})
				for _, w := range a.Windows {
					if g, ok := d.gauge(a, w); ok {
						agree(t, a.ID+"'s "+w.Key+" in USAGE", []viewSays{{"USAGE", gaugeSays(g)}, {"Detail", gaugeSays(detail.gauge(w.Key))}})
					}
				}
			}
			all := detailAt(hm.Doc, hm.Now, "")
			for _, w := range d.usage.windows {
				if room, ok := d.roomLeft(w.key); ok {
					agree(t, "all accounts' room of "+w.key, []viewSays{{"USAGE's rows, each to its limit", room}, {"Detail", roomSays(all.gauge(w.key))}})
				}
			}
		})
	}
}

func TestAllAccountsRoomIsNotThePools(t *testing.T) {
	i := hardMoment(t, "a week at its reserve when built")
	d := drawnAt(t, i.Doc, i.Now)
	pool, ok := d.usage.poolGauge("7d")
	if !ok {
		t.Fatal("USAGE draws no pool's week")
	}
	all := roomSays(detailAt(i.Doc, i.Now, "").gauge("7d"))
	if pooled := roomSays(pool); all == pooled {
		t.Errorf("all accounts' room of the week is the pool's, %q, want it to each limit, apart from the reserve the pool holds back", all)
	}
}

func hardMoment(t *testing.T, name string) statustest.HardMoment {
	t.Helper()
	for _, hm := range statustest.HardMoments(claudeLike) {
		if hm.Name == name {
			return hm
		}
	}
	t.Fatalf("no hard moment %q", name)
	return statustest.HardMoment{}
}

func detailAt(doc status.Document, now time.Time, id string) detailDrawn {
	var configured config.Accounts
	for _, a := range doc.Accounts {
		configured = append(configured, config.Account{ID: a.ID})
	}
	f := frameOf(160, 40).At(doc, now)
	f.View, f.Accounts = Accounts, AccountsShown{Shown: AccountsDetail, Accounts: configured, Chosen: id}
	return f.detailDrawn(doc, now, laidAt(f, doc, now))
}

const clauseApart = " · "

func (d drawn) routingSays(a status.AccountNow) string {
	said, _, _ := strings.Cut(standingWords(d.routing.accounts[d.place(a)].standing, false, 200).plain(), clauseApart)
	return said
}

func headSays(d detailDrawn) string {
	head := strings.TrimSpace(textOf(d.panel().rows(Look{}))[0])
	words := strings.TrimSpace(strings.TrimPrefix(head, listName(d.account).fitted(d.f.edge()).plain()))
	if strings.Contains(words, "back ") {
		return head
	}
	said, _, _ := strings.Cut(words, clauseApart)
	return said
}

func listSays(d detailDrawn, a status.AccountNow) string {
	d.l.list, d.l.names = true, d.f.listNames()
	c := growing(d.f.Width)
	d.list(c, 0, d.f.viewRows())
	return string([]rune(textOf(c.rows(Look{}))[a.Place*listApart])[d.l.dotAt()])
}

func gaugeSays(g gauge) string {
	used := "none"
	if !g.bar.empty {
		used = prose.Percent(g.bar.used)
	}
	return used + " " + staleness(g.bar.stale) + " " + g.words.full.plain()
}

func roomSays(g gauge) string {
	room, _, _ := strings.Cut(g.words.full.plain(), " ")
	return room
}

func (d drawn) roomLeft(key string) (string, bool) {
	room, of := 0.0, 0
	for _, a := range d.moment.Accounts {
		w, ok := a.Window(key)
		if !ok {
			continue
		}
		if g, ok := d.gauge(a, w); ok && !g.bar.empty {
			room, of = room+max(0, 1-g.bar.used), of+1
		}
	}
	if len(d.moment.Accounts) < 2 || of == 0 {
		return "", false
	}
	return roomSays(gauge{words: poolWords(room, of, false)}), true
}

func (b usageBlock) poolGauge(key string) (gauge, bool) {
	for _, r := range b.rows {
		if !r.pool {
			continue
		}
		for j, w := range b.windows {
			if w.key == key {
				return r.gauges[j], true
			}
		}
	}
	return gauge{}, false
}

func laidAt(f Frame, doc status.Document, now time.Time) detailLayout {
	l, _ := f.detailLaid(f.Moment(doc, now))
	return l
}
