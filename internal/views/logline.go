package views

import (
	"maps"
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

// The table's lines point at it, so a row is held once, and it's never changed
// in place: retelling makes a new one.
type loggedLine struct {
	row    RequestRow
	seq    int
	place  time.Time
	flight flight
	// sum is set only where the request has no id.
	sum    uint64
	routed routed
	shown  *lineDetails
}

type routed struct {
	tried        []ledger.Tried
	from, reason string
}

func routedOf(r *rowRecord, n interning) routed {
	return routed{tried: r.tried, from: n.of(r.from), reason: n.of(r.reason)}
}

type lineDetails struct {
	answer, served    string
	betas             []string
	system, maxTokens int
	effort            string
	stream            *bool
	blocks            []DetailBlock
	life              time.Duration
	windows           []claude.KeptWindow
	status            quota.Status
}

func detailsOf(r *lineRecord, n interning) *lineDetails {
	d := &lineDetails{
		answer: r.answer, served: n.of(r.served), system: r.system, maxTokens: r.maxTokens, effort: n.of(r.effort), stream: r.stream,
		blocks: r.blocks, windows: r.windows, status: r.limit,
	}
	for _, beta := range r.betas {
		d.betas = append(d.betas, n.of(beta))
	}
	d.life, _ = r.spend.CacheLife()
	return d
}

func (d *lineDetails) windowsRead(reserve float64) []claude.WindowRead {
	return claude.WindowsReadOf(d.windows, reserve)
}

func loggedLineOf(r *lineRecord, seq int, place time.Time, worth Worth, s *story, n interning) *loggedLine {
	logged := &loggedLine{row: lineFacts(&r.rowRecord, n), seq: seq, place: place, flight: r.flight, routed: routedOf(&r.rowRecord, n), shown: detailsOf(r, n)}
	if r.request == "" {
		logged.sum = r.summed()
	}
	logged.row.Worth = worth
	logged.row.toldBy(logged.routed, s)
	return logged
}

func (l *loggedLine) toldBy(s *story) *loggedLine {
	told := *l
	told.row.toldBy(l.routed, s)
	return &told
}

func (l *loggedLine) isRequest() bool {
	return l.row.Kind == RowRequest && l.row.Session != ""
}

// interning keeps each word's unique.Handle: without a handle held, the string
// alone doesn't keep its copy interned. A nil one holds none.
type interning map[unique.Handle[string]]struct{}

func (n interning) of(s string) string {
	h := unique.Make(s)
	if n != nil {
		n[h] = struct{}{}
	}
	return h.Value()
}

func mergedNames(under, over interning) interning {
	merged := maps.Clone(under)
	maps.Copy(merged, over)
	return merged
}

func heldName(held *stacked[interning], h unique.Handle[string]) bool {
	for layer := held; layer != nil; layer = layer.under {
		if _, ok := layer.top[h]; ok {
			return true
		}
	}
	return false
}
