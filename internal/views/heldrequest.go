package views

import (
	"cmp"
	"hash/maphash"
	"iter"
	"slices"
	"strings"
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/ledger"
)

// heldRequest is a session's line decoded once. It's a fraction of the line's
// size, and its names are interned as they repeat, so the store holds it in
// the line's place.
type heldRequest struct {
	flight
	dir, project, name, model, account, reason, from, class, agentID unique.Handle[string]
	geo, prompt, stop, tools                                         unique.Handle[string]
	upstream                                                         bool
	tried                                                            []ledger.Tried
	spend                                                            ledger.Spend
	life                                                             time.Duration
	// priced is unset till the worth is worked out, as a Log's story never does.
	worth  ledger.Worth
	priced bool
	sum    uint64
}

type decodedRequest struct {
	flight
	dir, project, name, model, account, reason, from, class, agentID, geo, prompt, stop string
	tools                                                                               []string
	upstream                                                                            bool
	tried                                                                               []ledger.Tried
	spend                                                                               ledger.Spend
}

func heldRequestOf(l *ledger.Line) heldRequest {
	return newHeldRequest(decodedOf(l))
}

// Every heldRequest is made here, from a line or a stored form.
func newHeldRequest(d decodedRequest) heldRequest {
	r := heldRequest{
		flight: d.flight, upstream: d.upstream, tried: d.tried, spend: d.spend,
		dir: unique.Make(d.dir), project: unique.Make(d.project), name: unique.Make(d.name), model: unique.Make(d.model), account: unique.Make(d.account), reason: unique.Make(d.reason),
		from: unique.Make(d.from), class: unique.Make(d.class), agentID: unique.Make(d.agentID), geo: unique.Make(d.geo),
		prompt: unique.Make(d.prompt), stop: unique.Make(d.stop), tools: unique.Make(strings.Join(d.tools, toolsApart)),
	}
	r.life, _ = r.spend.CacheLife()
	r.sum = r.summed()
	return r
}

func (r *heldRequest) place() sessionPlace {
	return sessionPlace{dir: r.dir.Value(), project: r.project.Value(), name: r.name.Value()}
}

func (d *decodedRequest) place() sessionPlace {
	return sessionPlace{dir: d.dir, project: d.project, name: d.name}
}

// No tool's name holds it.
const toolsApart = "\x00"

func (r *heldRequest) calls() iter.Seq[string] {
	return func(yield func(string) bool) {
		if all := r.tools.Value(); all != "" {
			for name := range strings.SplitSeq(all, toolsApart) {
				if !yield(name) {
					return
				}
			}
		}
	}
}

// One seed for the run: sums are never stored.
var sumsSeed = maphash.MakeSeed()

// A request restored from its stored form must sum as the one decoded from its
// line, so its spend goes in by Sum, never by the usage it was decoded from. A
// field added to heldRequest goes in here. Never compared with a line record's
// sum.
func (r *heldRequest) summed() uint64 {
	var h maphash.Hash
	h.SetSeed(sumsSeed)
	maphash.WriteComparable(&h, struct {
		flight
		dir, project, name, model, account, reason, from, class, agentID, geo, prompt, stop, tools string
		upstream                                                                                   bool
		tried                                                                                      int
		spend                                                                                      uint64
	}{
		r.flight, r.dir.Value(), r.project.Value(), r.name.Value(), r.model.Value(), r.account.Value(), r.reason.Value(), r.from.Value(), r.class.Value(), r.agentID.Value(),
		r.geo.Value(), r.prompt.Value(), r.stop.Value(), r.tools.Value(), r.upstream, len(r.tried), r.spend.Sum(sumsSeed),
	})
	for _, t := range r.tried {
		maphash.WriteComparable(&h, t)
	}
	return h.Sum64()
}

func heldRequestsOf(lines []ledger.Line) []heldRequest {
	requests := requestsIn(lines)
	slices.SortStableFunc(requests, inOrder)
	return requests
}

func requestsIn(lines []ledger.Line) []heldRequest {
	var requests []heldRequest
	for i := range lines {
		if isRequest(&lines[i]) {
			if requests == nil {
				requests = make([]heldRequest, 0, len(lines)-i)
			}
			requests = append(requests, heldRequestOf(&lines[i]))
		}
	}
	return requests
}

func pricedRequestsOf(lines []ledger.Line, prices ledger.Table, date string) []heldRequest {
	return pricedAt(heldRequestsOf(lines), prices, date)
}

func pricedAt(requests []heldRequest, prices ledger.Table, date string) []heldRequest {
	priced := slices.Clone(requests)
	for i := range priced {
		priced[i] = priced[i].pricedOn(prices, date)
	}
	return priced
}

func (r heldRequest) pricedOn(prices ledger.Table, date string) heldRequest {
	r.worth, r.priced = prices.SummedSpend(r.model.Value(), r.geo.Value(), r.spend, date)
	return r
}

func (r *heldRequest) spentInto(sp *ledger.Spent) {
	sp.Add(r.model.Value(), r.geo.Value(), r.spend)
}

func withRequests(held, added []heldRequest) []heldRequest {
	all := slices.Concat(held, added)
	slices.SortStableFunc(all, inOrder)
	return all
}

// The one order stories take requests in, so a story is told the same whichever
// file or place its lines were read from.
func inOrder(a, b heldRequest) int {
	return a.compare(b.flight)
}

func (f flight) compare(o flight) int {
	return cmp.Or(f.at.compare(o.at), f.end.compare(o.end), strings.Compare(f.request, o.request))
}

func (r *heldRequest) metered() bool {
	_, ok := r.spend.Tokens()
	return ok
}

// A request from before requests said their class is threaded by model alone.
func (r *heldRequest) thread() string {
	agentID, class, model := r.agentID.Value(), r.class.Value(), r.model.Value()
	switch {
	case agentID != "":
		return "agent " + agentID
	case class == ledger.ClassMain || class == ledger.ClassCompaction:
		return "conversation"
	case class == "":
		return "model " + model
	}
	return class + " " + model
}

type flight struct {
	request string
	at, end instant
}

func flightOf(l *ledger.Line) flight {
	return flight{request: l.Request, at: instantOf(l.At), end: instantOf(ended(l))}
}

func (f flight) arrived() time.Time {
	return f.at.time()
}

func (f flight) ended() time.Time {
	return f.end.time()
}

// Unix nanoseconds hold only the years 1678 to 2262, and a hand-edited line
// may give the zero time or one far off.
type instant struct {
	sec  int64
	nsec int32
}

func instantOf(t time.Time) instant {
	return instant{sec: t.Unix(), nsec: int32(t.Nanosecond())}
}

func (i instant) time() time.Time {
	return time.Unix(i.sec, int64(i.nsec)).UTC()
}

func (i instant) compare(o instant) int {
	return cmp.Or(cmp.Compare(i.sec, o.sec), cmp.Compare(i.nsec, o.nsec))
}

// The id must match while in flight, as ids are unique only while the router
// that gave them runs.
func (f flight) is(id string, at time.Time) bool {
	return f.request == id && f.inFlightAt(at)
}

func (f flight) inFlightAt(at time.Time) bool {
	return inFlight(at, f.arrived(), f.ended())
}

// A request with no id, from an older router, counts as often as it's given.
func (f flight) key() (lineKey, bool) {
	return lineKey{request: f.request, at: f.at}, f.request != ""
}
