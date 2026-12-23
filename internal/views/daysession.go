package views

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// DaySession is a session of a day, from its lines that day but Claude Code's
// quota checks. The request times are zero if it made none that day.
type DaySession struct {
	ID, Dir, Project, Name    string
	Lines                     int
	Last                      time.Time
	FirstRequest, LastRequest time.Time
	Uses                      []SessionUse
	naming                    naming
	moves                     []dayMove
}

type SessionUse struct {
	Account, Model string
	Requests       int
	Spent          ledger.Spent
	Tokens         quota.Tokens
}

type dayMove struct {
	at                      time.Time
	model, from, to, reason string
	tried                   []ledger.Tried
	rewrite                 *ledger.Spent
}

func DaySessions(day LogDay) []DaySession {
	return newDaySessions(true).with(day.records).sessions()
}

// DaySessionsOn is DaySessions of a past day in the pool read, from the day's
// stored side where it can be, else from its lines.
func DaySessionsOn(l Ledger, date string, p PoolRead) []DaySession {
	if side, ok := l.DaySide(date, RowsVersion); ok {
		if sessions, err := daySessionsIn(side, p); err == nil {
			return sessions
		}
	}
	return DaySessions(RecordsOf(p.Held(l.Day(date))))
}

// loose is what requests of no session spent, so the hours count every
// request. It's nil unless hourly. keys is nil in a fold of one read, and
// otherwise stops a line given again counting twice.
type daySessions struct {
	held   map[string]*foldedSession
	loose  accountHours
	keys   map[turnKey]int
	told   bool
	hourly bool
}

type foldedSession struct {
	DaySession
	requests []heldRequest
	hours    accountHours
	pools    []string
}

type accountHours map[string]*[24]ledger.Spent

func (h accountHours) add(r *lineRecord) {
	hours := h[r.account]
	if hours == nil {
		hours = new([24]ledger.Spent)
		h[r.account] = hours
	}
	hours[r.arrived().Local().Hour()].Add(r.model, r.geo, r.spend)
}

func (h accountHours) copied() accountHours {
	c := make(accountHours, len(h))
	for account, hours := range h {
		kept := *hours
		c[account] = &kept
	}
	return c
}

func newDaySessions(told bool) daySessions {
	return daySessions{held: make(map[string]*foldedSession), told: told}
}

// A line the ledger's files hold twice counts once, as in the List and the
// Log.
func (d daySessions) take(r *lineRecord, read *countedOnce) {
	id := r.countedSession
	if id == "" && (d.loose == nil || r.kind != RowRequest) {
		return
	}
	k := turnKeyOf(r)
	if read.again(k, d.keys[k]) {
		return
	}
	if d.keys != nil {
		d.keys[k]++
	}
	if id == "" {
		d.loose.add(r)
		return
	}
	s, ok := d.held[id]
	if !ok {
		s = &foldedSession{ID: id}
		if d.hourly {
			s.hours = accountHours{}
		}
		d.held[id] = s
	}
	s.Lines++
	s.Last = score.Later(s.Last, r.arrived())
	s.placed(r.place())
	s.pools = ledger.RecordingPool(s.pools, r.pool)
	if !r.isRequest() {
		return
	}
	s.requested(r)
	if s.hours != nil {
		s.hours.add(r)
	}
	if d.told {
		s.requests = append(s.requests, newHeldRequest(r.decodedRequest))
	}
}

func (s *DaySession) place() sessionPlace {
	return sessionPlace{dir: s.Dir, project: s.Project, name: s.Name}
}

func (s *DaySession) placed(q sessionPlace) {
	p := s.place().after(q)
	s.Dir, s.Project, s.Name = p.dir, p.project, p.name
}

// requested never writes where a copy of s may read.
func (s *DaySession) requested(r *lineRecord) {
	at := r.arrived()
	if s.FirstRequest.IsZero() || at.Before(s.FirstRequest) {
		s.FirstRequest = at
	}
	s.LastRequest = score.Later(s.LastRequest, at)
	s.naming.see(r.model, r.account, r.class, at)
	s.Uses = usedOn(s.Uses, r)
}

func usedOn(uses []SessionUse, r *lineRecord) []SessionUse {
	i, found := slices.BinarySearchFunc(uses, r, func(u SessionUse, r *lineRecord) int {
		return cmp.Or(strings.Compare(u.Account, r.account), strings.Compare(u.Model, r.model))
	})
	uses = slices.Clone(uses)
	if !found {
		uses = slices.Insert(uses, i, SessionUse{Account: r.account, Model: r.model})
	}
	u := &uses[i]
	u.Requests++
	u.Spent.Add(r.model, r.geo, r.spend)
	if tokens, ok := r.spend.Tokens(); ok {
		u.Tokens = quota.Tokens{
			Input: u.Tokens.Input + tokens.Input, Output: u.Tokens.Output + tokens.Output,
			CacheRead: u.Tokens.CacheRead + tokens.CacheRead, CacheWrite: u.Tokens.CacheWrite + tokens.CacheWrite,
		}
	}
	return uses
}

// with leaves d, and any copy of it, unchanged.
func (d daySessions) with(records []lineRecord) daySessions {
	if len(records) == 0 {
		return d
	}
	if d.keys != nil {
		d.keys = maps.Clone(d.keys)
	}
	if d.loose != nil {
		d.loose = d.loose.copied()
	}
	held := maps.Clone(d.held)
	changed := make(map[string]bool)
	for i := range records {
		id := records[i].countedSession
		if s, ok := held[id]; ok && !changed[id] {
			held[id], changed[id] = s.copied(), true
		}
	}
	d.held = held
	read := countedOnceOf(len(records))
	for i := range records {
		d.take(&records[i], read)
	}
	return d
}

// usedOn replaces uses whole, and requests and pools only grow, so clipping
// them is enough.
func (s *foldedSession) copied() *foldedSession {
	c := *s
	c.requests, c.pools = slices.Clip(s.requests), slices.Clip(s.pools)
	if s.hours != nil {
		c.hours = s.hours.copied()
	}
	return &c
}

func (d daySessions) folded() []foldedSession {
	folded := make([]foldedSession, 0, len(d.held))
	for _, s := range d.held {
		f := *s
		if d.told {
			f.moves = latestMoves(s.requests)
		}
		folded = append(folded, f)
	}
	slices.SortFunc(folded, func(a, b foldedSession) int { return cmp.Or(b.Last.Compare(a.Last), strings.Compare(a.ID, b.ID)) })
	return folded
}

func (d daySessions) sessions() []DaySession {
	folded := d.folded()
	sessions := make([]DaySession, len(folded))
	for i, s := range folded {
		sessions[i] = s.DaySession
	}
	return sessions
}

func latestMoves(requests []heldRequest) []dayMove {
	if !slices.ContainsFunc(requests, func(r heldRequest) bool { return r.from.Value() != "" }) {
		return nil
	}
	requests = slices.Clone(requests)
	slices.SortStableFunc(requests, inOrder)
	s := storyOf(requests, ledger.Table{}, LedgerDay{})
	var moves []dayMove
	for i := range s.moves {
		if m := &s.moves[i]; s.latestMove(m.model) == m {
			moves = append(moves, dayMoveOf(m))
		}
	}
	return moves
}

func dayMoveOf(m *move) dayMove {
	d := dayMove{at: m.at, model: m.model, from: m.from, to: m.to, reason: m.reason, tried: m.tried}
	if r := m.rewrote; r != nil {
		var writes ledger.Spent
		writes.AddCacheWrites(m.model, r.geo.Value(), r.spend)
		d.rewrite = &writes
	}
	return d
}

// storedDaySession is a DaySession as a day's side stores it: times as Unix
// nanoseconds, 0 for none, zeros left out. A head stands only if its bounds are
// the day's, so no time held overflows.
type storedDaySession struct {
	ID           string          `json:"id"`
	Dir          string          `json:"dir,omitzero"`
	Project      string          `json:"project,omitzero"`
	Name         string          `json:"name,omitzero"`
	Lines        int             `json:"lines,omitzero"`
	Last         int64           `json:"last,omitzero"`
	FirstRequest int64           `json:"first_request,omitzero"`
	LastRequest  int64           `json:"last_request,omitzero"`
	Uses         []storedUse     `json:"uses,omitempty"`
	Main         storedSighting  `json:"main,omitzero"`
	Latest       storedSighting  `json:"latest,omitzero"`
	Moves        []storedDayMove `json:"moves,omitempty"`
	Pools        []string        `json:"pools,omitempty"`
}

type storedUse struct {
	Account  string       `json:"account,omitzero"`
	Model    string       `json:"model,omitzero"`
	Requests int          `json:"requests,omitzero"`
	Spent    ledger.Spent `json:"spent"`
	Tokens   storedTokens `json:"tokens,omitzero"`
}

type storedTokens struct {
	Input      int `json:"i,omitzero"`
	Output     int `json:"o,omitzero"`
	CacheRead  int `json:"r,omitzero"`
	CacheWrite int `json:"w,omitzero"`
}

type storedDayMove struct {
	At      int64         `json:"at"`
	Model   string        `json:"model,omitzero"`
	From    string        `json:"from,omitzero"`
	To      string        `json:"to,omitzero"`
	Reason  string        `json:"reason,omitzero"`
	Tried   []storedTried `json:"tried,omitempty"`
	Rewrite *ledger.Spent `json:"rewrite,omitempty"`
}

func (s DaySession) stored() storedDaySession {
	stored := storedDaySession{
		ID: s.ID, Dir: s.Dir, Project: s.Project, Name: s.Name, Lines: s.Lines, Last: sideNanos(s.Last),
		FirstRequest: sideNanos(s.FirstRequest), LastRequest: sideNanos(s.LastRequest),
		Main: s.naming.main.stored(), Latest: s.naming.latest.stored(),
	}
	for _, u := range s.Uses {
		t := u.Tokens
		stored.Uses = append(stored.Uses, storedUse{
			Account: u.Account, Model: u.Model, Requests: u.Requests, Spent: u.Spent,
			Tokens: storedTokens{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite},
		})
	}
	for _, m := range s.moves {
		stored.Moves = append(stored.Moves, storedDayMove{
			At: sideNanos(m.at), Model: m.model, From: m.from, To: m.to, Reason: m.reason, Tried: storedTriedOf(m.tried), Rewrite: m.rewrite,
		})
	}
	return stored
}

func (s storedDaySession) daySession() DaySession {
	d := DaySession{
		ID: s.ID, Dir: s.Dir, Project: s.Project, Name: s.Name, Lines: s.Lines, Last: sideTime(s.Last),
		FirstRequest: sideTime(s.FirstRequest), LastRequest: sideTime(s.LastRequest),
		naming: naming{main: s.Main.sighting(), latest: s.Latest.sighting()},
	}
	for _, u := range s.Uses {
		t := u.Tokens
		d.Uses = append(d.Uses, SessionUse{
			Account: u.Account, Model: u.Model, Requests: u.Requests, Spent: u.Spent,
			Tokens: quota.Tokens{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite},
		})
	}
	for _, m := range s.Moves {
		d.moves = append(d.moves, dayMove{at: sideTime(m.At), model: m.Model, from: m.From, to: m.To, reason: m.Reason, tried: triedOf(m.Tried), rewrite: m.Rewrite})
	}
	return d
}

func sideNanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func sideTime(nanos int64) time.Time {
	if nanos == 0 {
		return time.Time{}
	}
	return time.Unix(0, nanos).UTC()
}

// The error is the ledger's to wrap, with the day's date.
func daySideOf(sessions []foldedSession) (json.RawMessage, error) {
	stored := make([]storedDaySession, len(sessions))
	for i, s := range sessions {
		stored[i] = s.stored()
		stored[i].Pools = ledger.StoredPools(s.pools)
	}
	return json.Marshal(stored)
}

var errSplitSession = errors.New("a session of the day recorded lines in the pool read and in another")

// daySessionsIn fails with errSplitSession if the read keeps only some of a
// session's lines, so the caller reads the lines instead.
func daySessionsIn(side json.RawMessage, p PoolRead) ([]DaySession, error) {
	var stored []storedDaySession
	if err := json.Unmarshal(side, &stored); err != nil {
		return nil, fmt.Errorf("a day's side: %w", err)
	}
	sessions := make([]DaySession, 0, len(stored))
	for _, s := range stored {
		switch some, all := p.keepsOf(ledger.RecordedPools(s.Pools)); {
		case !some:
			continue
		case !all:
			return nil, errSplitSession
		}
		sessions = append(sessions, s.daySession())
	}
	return sessions, nil
}
