package idmove

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/redact"
)

const takenSuffix = ".taken"

func (m *Mover) decide(ctx context.Context) error {
	draft, record, err := m.standing()
	if err != nil {
		return err
	}
	told, err := m.historyAccounts()
	if err != nil {
		return err
	}
	held, err := m.tokenFiles()
	if err != nil {
		return err
	}
	d := deciding{configured: configuredIn(draft), labels: labelsIn(draft), seen: told.seen, used: told.used, tokened: held, now: m.now(), random: m.random()}
	d.record = &record
	if !d.undecided() {
		return nil
	}
	withTokens := d.withTokens()
	answers, err := m.ask(ctx, withTokens)
	if err != nil {
		return err
	}
	if u := unansweredOf(withTokens, answers); u != nil {
		return u
	}
	d.answers = answers
	if takes, tokenless := d.mayTakeAStray(), d.anyTokenless(); takes || tokenless {
		strays := d.strays()
		if !tokenless {
			strays = d.inHistory(strays)
		}
		asked, err := m.ask(ctx, strays)
		if err != nil {
			return err
		}
		maps.Copy(answers, asked)
		if u := d.holding(strays, asked, takes); u != nil {
			return u
		}
	}
	return m.record().Update(func(r *identity.Record) error {
		d.record, d.answers = r, answers
		return d.decide()
	})
}

func configuredIn(draft *config.Draft) []string {
	if draft.Config() == nil {
		return nil
	}
	return draft.Config().Accounts.IDs()
}

func labelsIn(draft *config.Draft) map[string]string {
	labels := make(map[string]string)
	if draft.Config() == nil {
		return labels
	}
	for _, a := range draft.Config().Accounts {
		labels[strings.ToLower(a.ID)] = a.Label
	}
	return labels
}

type answerKind int

const (
	naming answerKind = iota
	nameless
	// unanswered also covers an answer that doesn't count yet.
	unanswered
	unusable
)

// why has any token in it redacted.
type answer struct {
	kind         answerKind
	organization string
	why          string
}

// A token file being written can't be read for a moment, and the API may leave out the organization
// for one.
func (a answer) doubtful() bool {
	return a.kind == unusable || a.kind == nameless
}

// APIStatus is 0 if the API didn't answer, including where something in between answered in
// its place.
type answered interface {
	error
	APIStatus() int
}

// Unanswered matches ErrUnanswered. Account is the id the account had.
type Unanswered struct {
	Account, Why string
}

func (u *Unanswered) Error() string {
	return fmt.Sprintf("%s: %s: %s", ErrUnanswered, u.Account, u.Why)
}

func (u *Unanswered) Is(target error) bool {
	return target == ErrUnanswered
}

func unansweredOf(ids []string, answers map[string]answer) *Unanswered {
	for _, id := range ids {
		if a := answers[id]; a.kind == unanswered {
			return &Unanswered{Account: id, Why: a.why}
		}
	}
	return nil
}

func (m *Mover) ask(ctx context.Context, ids []string) (map[string]answer, error) {
	answers := make(map[string]answer, len(ids))
	for _, id := range ids {
		a, err := m.answerFor(ctx, id)
		if err != nil {
			return nil, err
		}
		answers[id] = a
	}
	return answers, nil
}

func (m *Mover) answerFor(ctx context.Context, id string) (answer, error) {
	a, err := m.look(ctx, id)
	if err != nil {
		return answer{}, err
	}
	for looks := 1; a.doubtful(); looks++ {
		if looks == mostLooks {
			return answer{kind: unanswered, why: a.why}, nil
		}
		if err := pause(ctx, m.again()); err != nil {
			return answer{}, err
		}
		if m.lookingAgain != nil {
			m.lookingAgain(id)
		}
		next, err := m.look(ctx, id)
		if err != nil {
			return answer{}, err
		}
		agreed := next.kind == a.kind
		a = next
		if agreed {
			break
		}
	}
	if a.kind == unusable {
		logger.Warn("can't read an account's token file, looked at twice, so the move takes it as no token", "account", id, "error", a.why)
	}
	return m.lasting(id, a), nil
}

func (m *Mover) look(ctx context.Context, id string) (answer, error) {
	token, err := m.Tokens.Read(id)
	if err != nil {
		delete(m.nameless, id)
		logger.Info("can't read an account's token file to move the account onto its id", "account", id, "error", err)
		return answer{kind: unusable, why: err.Error()}, nil
	}
	organization, err := m.Organizations.Organization(ctx, token)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return answer{}, ctxErr
	}
	if organization != "" {
		delete(m.nameless, id)
		return answer{kind: naming, organization: organization}, nil
	}
	why := "the API's answer named no organization"
	if err != nil {
		why = redact.Text(err.Error(), token.Reveal())
	}
	if !namesNone(err) {
		logger.Info("the API didn't answer for an account's token, which the id it moves onto waits on", "account", id, "error", why)
		return answer{kind: unanswered, why: why}, nil
	}
	m.heardNameless(id)
	return answer{kind: nameless, why: why}, nil
}

// A streak is a run of answers naming no organization. A naming answer, an unreadable token
// file or a gap of more than Lasts ends it.
type streak struct {
	first, last time.Time
}

func (m *Mover) heardNameless(id string) {
	now := m.tick()
	s, ok := m.nameless[id]
	// After a gap the API may have answered otherwise, unasked.
	if !ok || now.Sub(s.last) > m.lasts() {
		s.first = now
	}
	s.last = now
	if m.nameless == nil {
		m.nameless = make(map[string]streak)
	}
	m.nameless[id] = s
}

func namesNone(err error) bool {
	if err == nil {
		return true
	}
	a, ok := errors.AsType[answered](err)
	return ok && !asksAgain(a.APIStatus())
}

func asksAgain(status int) bool {
	switch status {
	case 0, http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return status >= http.StatusInternalServerError
}

// lasting counts an answer naming no organization only after a streak of Lasts. A passing
// one, as from an incident or a captive portal, then never decides an id for good, or a
// different one on each Mac sharing the config.
func (m *Mover) lasting(id string, a answer) answer {
	if a.kind != nameless {
		return a
	}
	if m.tick().Sub(m.nameless[id].first) < m.lasts() {
		return answer{kind: unanswered, why: a.why}
	}
	logger.Warn("the API's answers for an account's token have named no organization for a while, so it moves as one without", "account", id, "why", a.why)
	return a
}

func (m *Mover) tokenFiles() (map[string]string, error) {
	entries, err := os.ReadDir(m.Tokens.Dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	held := make(map[string]string)
	for _, e := range entries {
		name := e.Name()
		fileOrLink := e.Type().IsRegular() || e.Type()&os.ModeSymlink != 0
		if fileOrLink && !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, takenSuffix) && config.CheckID(name) == nil {
			held[strings.ToLower(name)] = name
		}
	}
	return held, nil
}

// id is as the history first spells it. first and last are dates, "" if no day names it.
type seenDays struct {
	id, first, last string
}

func (s seenDays) on(date string) seenDays {
	if date == "" {
		return s
	}
	if s.first == "" || date < s.first {
		s.first = date
	}
	s.last = max(s.last, date)
	return s
}

// used holds the accounts this Mac used. The router's state file and events don't count:
// they follow the config, which may name accounts with no token here.
type accountsTold struct {
	seen map[string]seenDays
	used map[string]bool
}

func (t *accountsTold) noting(date string) func(id string, use bool) {
	return func(id string, use bool) {
		key := strings.ToLower(id)
		s := t.seen[key].on(date)
		s.id = cmp.Or(s.id, id)
		t.seen[key] = s
		t.used[key] = t.used[key] || use
	}
}

func (m *Mover) historyAccounts() (*accountsTold, error) {
	if m.told != nil {
		return m.told, nil
	}
	h := m.history()
	t := &accountsTold{seen: make(map[string]seenDays), used: make(map[string]bool)}
	for _, kind := range []struct {
		files *dayfile.Files
		names names
	}{
		{h.Readings, readingNames},
		{h.Events, eventNames},
		{h.Ledger.Files(), lineNames},
	} {
		if err := visitAll(kind.files, kind.names, t.noting); err != nil {
			return nil, err
		}
	}
	if err := visitSummaries(h.Ledger.Files().Dir, t.noting); err != nil {
		return nil, err
	}
	state, err := os.ReadFile(filepath.Join(m.StateDir, stateName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	stateNames.visit(state, t.noting(""))
	m.told = t
	return t, nil
}

func visitAll(files *dayfile.Files, n names, noting func(date string) func(id string, use bool)) error {
	dates, err := files.All()
	if err != nil {
		return err
	}
	for _, date := range dates {
		note := noting(date)
		_, _, err := dayfile.ReadDay(files, date, func(line []byte) (struct{}, bool) {
			n.visit(line, note)
			return struct{}{}, true
		}, func(struct{}) bool { return true })
		switch {
		case errors.Is(err, dayfile.ErrDamaged):
			logger.Info("a day's compressed file is damaged, so it's read up to its damage, which the move's rewrite repairs", "day", date, "error", err)
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	return nil
}

func visitSummaries(dir string, noting func(date string) func(id string, use bool)) error {
	dates, err := ledger.SummaryDates(dir)
	if err != nil {
		return err
	}
	for _, date := range dates {
		data, err := os.ReadFile(ledger.SummaryFile(dir, date))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		note := noting(date)
		summaryNames.visit(data, note)
		for _, id := range usedIn(data) {
			note(id, true)
		}
	}
	return nil
}

// usedIn leaves out an account the summary only shows sessions moved off: that's no use of it.
func usedIn(data []byte) []string {
	var summary struct {
		Accounts []struct {
			Account  string                     `json:"account"`
			Models   []json.RawMessage          `json:"models"`
			Sessions int                        `json:"sessions"`
			Highest  map[string]json.RawMessage `json:"highest"`
		} `json:"accounts"`
	}
	if json.Unmarshal(data, &summary) != nil {
		return nil
	}
	var used []string
	for _, a := range summary.Accounts {
		if len(a.Models) > 0 || a.Sessions > 0 || len(a.Highest) > 0 {
			used = append(used, a.Account)
		}
	}
	return used
}

type deciding struct {
	record *identity.Record
	// The maps are keyed by id in lower case, except answers.
	configured []string
	labels     map[string]string
	answers    map[string]answer
	seen       map[string]seenDays
	used       map[string]bool
	tokened    map[string]string
	now        time.Time
	random     io.Reader
	decided    map[string]bool
}

func (d *deciding) undecided() bool {
	return slices.ContainsFunc(d.configured, func(id string) bool { return !d.known(id) }) || len(d.removedBefore()) > 0
}

func (d *deciding) withTokens() []string {
	return slices.DeleteFunc(slices.Clone(d.configured), func(id string) bool { return d.known(id) || !d.hasToken(id) })
}

func (d *deciding) tokenless() []string {
	return slices.DeleteFunc(slices.Clone(d.configured), func(id string) bool { return d.known(id) || d.usable(id) })
}

func (d *deciding) anyTokenless() bool {
	return len(d.tokenless()) > 0
}

// holding waits on unanswered token files, so a Mac starting before its network is up still
// joins the accounts another moved. If one may join an account, any of them matters, because
// preferred can't rank them without their answers.
func (d *deciding) holding(strays []string, asked map[string]answer, takes bool) *Unanswered {
	switch {
	case d.mayJoin():
		return unansweredOf(strays, asked)
	case takes:
		return unansweredOf(d.inHistory(strays), asked)
	}
	return nil
}

func (d *deciding) mayJoin() bool {
	tokenless := d.tokenless()
	taken, _ := d.claims(d.withTokens(), tokenless, nil)
	return slices.ContainsFunc(tokenless, func(id string) bool {
		_, ok := taken[id]
		return !ok && d.madeElsewhere(id)
	})
}

func (d *deciding) inHistory(strays []string) []string {
	return slices.DeleteFunc(slices.Clone(strays), func(stray string) bool {
		_, seen := d.seen[strings.ToLower(stray)]
		return !seen
	})
}

func (d *deciding) mayTakeAStray() bool {
	return slices.ContainsFunc(d.configured, func(id string) bool {
		if e, held := d.record.ByID(id); held {
			return e.Organization != "" && e.Was == ""
		}
		return ownSpelled(d.answers[id].organization, id)
	})
}

func ownSpelled(organization, id string) bool {
	return organization != "" && identity.WellFormed(id) && identity.Spells(organization, id)
}

func (d *deciding) claims(claimants, tokenless []string, held map[string]bool) (map[string]string, map[string]bool) {
	claimed := make(map[string]string)
	held = maps.Clone(held)
	if held == nil {
		held = make(map[string]bool)
	}
	for _, claimant := range claimants {
		organization := d.answers[claimant].organization
		if _, known := d.record.ByOrganization(organization); organization == "" || known || held[organization] {
			continue
		}
		held[organization] = true
		free := slices.DeleteFunc(slices.Clone(tokenless), func(id string) bool {
			_, ok := claimed[id]
			return ok
		})
		if id, ok := d.spelledBy(organization, free); ok {
			claimed[id] = claimant
		}
	}
	return claimed, held
}

// This Mac used every account it could route by before the move, so a generated id it never
// used is another Mac's.
func (d *deciding) madeElsewhere(id string) bool {
	return identity.WellFormed(id) && !d.used[strings.ToLower(id)]
}

func (d *deciding) strays() []string {
	var strays []string
	for _, name := range d.tokened {
		if !d.isConfigured(name) && !d.known(name) {
			strays = append(strays, name)
		}
	}
	slices.Sort(strays)
	return strays
}

func (d *deciding) decide() error {
	d.decided = make(map[string]bool)
	var tokenless []string
	for _, id := range d.configured {
		switch {
		case d.known(id):
		case d.usable(id):
			if err := d.byToken(id); err != nil {
				return err
			}
		default:
			tokenless = append(tokenless, id)
		}
	}
	// idOf may have given one of these ids to a token's account since.
	tokenless = slices.DeleteFunc(tokenless, d.known)
	joined := d.join(tokenless)
	for _, id := range tokenless {
		if !joined[id] {
			if err := d.withoutToken(id); err != nil {
				return err
			}
		}
	}
	d.formers()
	for _, was := range d.removedBefore() {
		if err := d.removed(was); err != nil {
			return err
		}
	}
	return nil
}

// An account keeping its id is added, not moved: as moved, the move would wait forever for the
// router to stop routing by that id.
func (d *deciding) byToken(was string) error {
	a, ok := d.answers[was]
	if !ok {
		return ErrUnanswered
	}
	id, organization, returning, err := d.idOf(a.organization, was)
	if err != nil {
		return err
	}
	switch {
	case returning:
		d.record.Return(id, organization)
		d.record.Former(id, was)
	case strings.EqualFold(id, was):
		d.record.Add(id, organization, d.now)
	default:
		d.record.Move(id, organization, was, d.now)
	}
	d.decide1(id)
	logger.Info("an account moves onto its id", "was", was, "id", id, "organization_known", organization != "")
	return nil
}

func (d *deciding) idOf(organization, was string) (id, known string, returning bool, err error) {
	if organization == "" {
		id, err := d.randomID()
		return id, "", false, err
	}
	e, ok := d.record.ByOrganization(organization)
	switch {
	case !ok:
		if id, spelled := d.spelledBy(organization, d.tokenless()); spelled {
			return id, organization, false, nil
		}
		// Another Mac moved it, and it got a token here before this Mac moved.
		// Derive would count the id as held and spell a longer one.
		if ownSpelled(organization, was) {
			return was, organization, false, nil
		}
		return d.record.Derive(organization, d.held()), organization, false, nil
	case !d.isConfigured(e.ID) && !d.decided[strings.ToLower(e.ID)] && (e.Was == "" || strings.EqualFold(e.Was, was)):
		return e.ID, organization, true, nil
	}
	logger.Warn("an account's token is of another account's subscription, so it moves onto a random id", "was", was, "other", e.ID)
	id, err = d.randomID()
	return id, "", false, err
}

// spelledBy takes the longest id, because the ids an organization spells nest and Derive uses
// a longer one only if the shorter is held. The config's order settles any tie.
func (d *deciding) spelledBy(organization string, tokenless []string) (string, bool) {
	var spelled string
	for _, id := range tokenless {
		if len(id) > len(spelled) && d.madeElsewhere(id) && identity.Spells(organization, id) {
			spelled = id
		}
	}
	return spelled, spelled != ""
}

// A token file the history doesn't name joins too: it gives the account its token.
func (d *deciding) join(tokenless []string) map[string]bool {
	joins, _ := d.claims(d.preferred(d.strays(), d.spelling(tokenless)), tokenless, nil)
	joined := make(map[string]bool, len(joins))
	for _, id := range tokenless {
		stray, ok := joins[id]
		if !ok {
			continue
		}
		d.record.Move(id, d.answers[stray].organization, stray, d.now)
		d.decide1(id)
		joined[id] = true
		logger.Info("an account another Mac moved takes its token file here", "was", stray, "id", id)
	}
	return joined
}

// The record keeps one former id an account, so formers takes token files in preferred order.
func (d *deciding) formers() {
	for _, stray := range d.preferred(d.inHistory(d.strays()), d.holderOf) {
		if id, ok := d.holderOf(d.answers[stray].organization); ok && d.record.Former(id, stray) {
			logger.Info("a token file of a configured account's organization is the account's, by its former id", "was", stray, "id", id)
		}
	}
}

func (d *deciding) holderOf(organization string) (string, bool) {
	e, ok := d.record.ByOrganization(organization)
	return e.ID, ok && d.isConfigured(e.ID)
}

func (d *deciding) spelling(tokenless []string) func(organization string) (string, bool) {
	return func(organization string) (string, bool) {
		return d.spelledBy(organization, tokenless)
	}
}

func (d *deciding) preferred(strays []string, accountOf func(organization string) (string, bool)) []string {
	type ranked struct {
		name, last      string
		labelled, named int
	}
	ranks := make([]ranked, len(strays))
	for i, stray := range strays {
		seen, named := d.seen[strings.ToLower(stray)]
		ranks[i] = ranked{name: stray, last: seen.last}
		if named {
			ranks[i].named = 1
		}
		organization := d.answers[stray].organization
		// The Mac that moved an account with no label labels it by its old id.
		if id, ok := accountOf(organization); organization != "" && ok && strings.EqualFold(d.labels[strings.ToLower(id)], stray) {
			ranks[i].labelled = 1
		}
	}
	slices.SortFunc(ranks, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(b.labelled, a.labelled), cmp.Compare(b.last, a.last), cmp.Compare(b.named, a.named), cmp.Compare(a.name, b.name))
	})
	ordered := make([]string, len(ranks))
	for i, r := range ranks {
		ordered[i] = r.name
	}
	return ordered
}

func (d *deciding) withoutToken(was string) error {
	if d.madeElsewhere(was) {
		d.record.Add(was, "", d.now)
		d.decide1(was)
		return nil
	}
	id, err := d.randomID()
	if err != nil {
		return err
	}
	d.record.Move(id, "", was, d.now)
	d.decide1(id)
	logger.Info("an account without a token file moves onto a random id", "was", was, "id", id)
	return nil
}

func (d *deciding) removedBefore() []string {
	var removed []string
	for _, s := range d.seen {
		if config.CheckID(s.id) == nil && !d.isConfigured(s.id) && !d.known(s.id) {
			removed = append(removed, s.id)
		}
	}
	slices.Sort(removed)
	return removed
}

func (d *deciding) removed(was string) error {
	id, err := d.randomID()
	if err != nil {
		return err
	}
	added, removed := d.now, d.now
	seen := d.seen[strings.ToLower(was)]
	if start, _, ok := dayfile.Day(seen.first); ok {
		added = start
	}
	if last, ok := lastSecondOf(seen.last); ok && last.Before(d.now) {
		removed = last
	}
	d.record.RemovedBefore(id, was, added, removed)
	d.decide1(id)
	logger.Info("an account removed before ids were made goes into the accounts record", "was", was, "id", id)
	return nil
}

// The day's end is the next day's start, so a second less keeps the time on its own day.
func lastSecondOf(date string) (time.Time, bool) {
	_, end, ok := dayfile.Day(date)
	return end.Add(-time.Second), ok
}

func (d *deciding) randomID() (string, error) {
	return d.record.Random(d.random, d.held())
}

func (d *deciding) decide1(id string) {
	d.decided[strings.ToLower(id)] = true
}

// held leaves out the record's own ids, which Derive and Random already avoid.
func (d *deciding) held() []string {
	held := slices.Clone(d.configured)
	for id := range d.seen {
		held = append(held, id)
	}
	for _, name := range d.tokened {
		held = append(held, name)
	}
	for id := range d.decided {
		held = append(held, id)
	}
	return held
}

func (d *deciding) known(id string) bool {
	_, byID := d.record.ByID(id)
	_, byWas := d.record.ByWas(id)
	return byID || byWas
}

func (d *deciding) isConfigured(id string) bool {
	_, found := findFold(d.configured, id)
	return found
}

func (d *deciding) hasToken(id string) bool {
	_, ok := d.tokened[strings.ToLower(id)]
	return ok
}

// An account not asked about yet is usable if it has a token file.
func (d *deciding) usable(id string) bool {
	a, asked := d.answers[id]
	return d.hasToken(id) && (!asked || a.kind != unusable)
}

func findFold(ids []string, id string) (string, bool) {
	i := slices.IndexFunc(ids, func(held string) bool { return strings.EqualFold(held, id) })
	if i < 0 {
		return "", false
	}
	return ids[i], true
}

func sortedOnce(dates []string) []string {
	slices.Sort(dates)
	return slices.Compact(dates)
}
