package watch

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func (w busyWorld) acmeLately() string {
	return busySession(busySeat(busyDays-1, 4))
}

func (h *harness) firstShown(view dashboard.View, landed func(Model) bool) {
	h.t.Helper()
	h.model.view = view
	h.deliver(h.update(nudgeMsg{})...)
	if !landed(h.model) {
		h.t.Fatalf("%v didn't read what it shows", view)
	}
}

type digestsMovedOn struct {
	views.Digests
	version int
}

func (d digestsMovedOn) Version() int {
	return d.version
}

func BenchmarkThePooledTabs(b *testing.B) {
	one, two := newPooledWorld(b, start, onePool), newPooledWorld(b, start, twoPools)
	for _, on := range []struct {
		name    string
		w       busyWorld
		read    views.PoolRead
		session string
	}{
		{"one pool, every pool's", one, views.PoolRead{}, one.longest()},
		{"one pool, Default's", one, onePoolRead(), one.longest()},
		{"two pools, every pool's", two, views.PoolRead{}, two.longest()},
		{"two pools, Default's", two, twoPoolsRead("b2n8"), two.longest()},
		{"two pools, Acme's", two, twoPoolsRead("q7mt"), two.acmeLately()},
	} {
		b.Run(on.name+"/opening Sessions", func(b *testing.B) {
			h := on.w.harnessIn(b, on.read)
			if h.model.sessionsTab.listed {
				b.Fatal("the List was read before Sessions showed")
			}
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.firstShown(dashboard.Sessions, func(m Model) bool { return m.sessionsTab.listed })
			}
		})
		b.Run(on.name+"/opening a session's page", func(b *testing.B) {
			h := on.w.onDetailIn(b, on.read, on.session)
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.entered(on.session)
			}
		})
		b.Run(on.name+"/opening Accounts", func(b *testing.B) {
			h := on.w.harnessIn(b, on.read)
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.firstShown(dashboard.Accounts, func(m Model) bool { return m.past.last.held() })
			}
		})
		b.Run(on.name+"/opening Trends", func(b *testing.B) {
			h := on.w.harnessIn(b, on.read)
			h.model.graphs = dashboard.GraphsSectionsNamed([]string{"week", "when"})
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.firstShown(dashboard.Graphs, func(m Model) bool { return m.past.last.held() })
			}
		})
	}
	b.Run("the first pass of a ledger opened afresh, every digest due", func(b *testing.B) {
		version := views.DigestVersion
		for b.Loop() {
			b.StopTimer()
			version++
			l := two.ledger(ledger.Digesting(digestsMovedOn{version: version}))
			b.StartTimer()
			l.DigestEnded(b.Context(), start)
		}
	})
}

// The session resumed every day is Default's for two weeks, then Acme's, so each
// later digest holds its state shared between them.
func splitPools(g, d int) (account, pool string) {
	if g == busyLong && d >= busyDays/2 {
		return acmeBusy[0], "q7mt"
	}
	return twoPools(g, d)
}

func (w busyWorld) runningIn(route busyRouting, pool string) []status.Session {
	today := busyDays - 1
	var in []status.Session
	for j, s := range w.running() {
		if _, routed := route(busySeat(today, j), today); routed == pool {
			in = append(in, s)
		}
	}
	return in
}

func BenchmarkASplitSession(b *testing.B) {
	w := newPooledWorld(b, start, splitPools)
	for _, pool := range []struct{ name, id string }{{"Default's", "b2n8"}, {"Acme's", "q7mt"}} {
		read := twoPoolsRead(pool.id)
		b.Run(pool.name+"/opening Sessions", func(b *testing.B) {
			h := w.harnessListing(b, read, w.runningIn(splitPools, pool.id))
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.firstShown(dashboard.Sessions, func(m Model) bool { return m.sessionsTab.listed })
			}
		})
		b.Run(pool.name+"/opening its page", func(b *testing.B) {
			h := w.onDetailIn(b, read, w.longest())
			fresh := h.model
			for b.Loop() {
				h.model, h.timers, h.waits = fresh, nil, nil
				h.entered(w.longest())
			}
		})
	}
	b.Run("the first pass of a ledger opened afresh, every digest due", func(b *testing.B) {
		version := views.DigestVersion
		for b.Loop() {
			b.StopTimer()
			version++
			l := w.ledger(ledger.Digesting(digestsMovedOn{version: version}))
			b.StartTimer()
			l.DigestEnded(b.Context(), start)
		}
		digests, parts := w.builtBytes(b)
		b.ReportMetric(float64(digests), "digest-B")
		b.ReportMetric(float64(parts), "parts-B")
	})
}

func (w busyWorld) builtBytes(tb testing.TB) (digests, parts int64) {
	tb.Helper()
	err := filepath.WalkDir(ledger.Dir(w.state), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch name := d.Name(); {
		case strings.HasPrefix(name, "digest-"):
			digests += info.Size()
		case strings.HasPrefix(name, "parts-"):
			parts += info.Size()
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return digests, parts
}
