package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

// As ccusage counts them: CacheWrite is the five-minute and hour writes together.
type Tokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheWrite int `json:"cache_write"`
	CacheRead  int `json:"cache_read"`
	Total      int `json:"total"`
}

func (t *Tokens) count(given quota.Tokens) {
	t.Input += given.Input
	t.Output += given.Output
	t.CacheWrite += given.CacheWrite
	t.CacheRead += given.CacheRead
	t.Total += given.Input + given.Output + given.CacheWrite + given.CacheRead
}

type TokenWeek struct {
	Week string `json:"week"`
	Tokens
	Worth
	Against
	ByAccount []AccountTokens `json:"by_account,omitempty"`
	ByModel   []ModelTokens   `json:"by_model,omitempty"`
	ByAsker   []AskerTokens   `json:"by_asker,omitempty"`
	ByKind    []KindWorth     `json:"by_kind,omitempty"`
}

// Its account is "".
const NoAccount = "no account"

type AccountTokens struct {
	Account string `json:"account,omitempty"`
	status.AccountName
	Tokens
	Worth
	ByModel []ModelTokens `json:"by_model,omitempty"`
}

// Model is the version table's shortest id, or its own where the table has none. On is by worth,
// most first.
type ModelTokens struct {
	Model    string   `json:"model"`
	On       []string `json:"on,omitempty"`
	OnLabels []string `json:"on_labels,omitempty"`
	Tokens
	Worth
}

func tokensOf(days []Day, p plans, names status.Names, v versions, from string, weekStarts time.Weekday) []TokenWeek {
	periods := tokenPeriodsOf(days, p, names, v, from, TokensByWeek.shape(weekStarts))
	weeks := make([]TokenWeek, len(periods))
	for i, t := range periods {
		weeks[i] = TokenWeek{Week: t.First, Tokens: t.Tokens, Worth: t.Worth, Against: t.Against, ByAccount: t.ByAccount, ByModel: t.ByModel,
			ByAsker: t.ByAsker, ByKind: t.ByKind}
	}
	return weeks
}

func tokenPeriodsOf(days []Day, p plans, names status.Names, v versions, from string, by periodShape) []TokenPeriod {
	periods := []TokenPeriod{}
	for _, s := range spansOf(days, by.key) {
		period := tokenPeriodOf(s, p, names, v)
		period.Against = p.against(accountWorths(s.days), by.priced(s.key, from))
		periods = append(periods, period)
	}
	return periods
}

// An account with no model used (windows only, or quota checks only) gets no row.
func tokenPeriodOf(s span, p plans, names status.Names, v versions) TokenPeriod {
	period := TokenPeriod{First: s.key}
	models, accounts, askers := modelTally{}, accountTally{}, askerTally{}
	var costs ledger.Costs
	for _, d := range s.days {
		for _, a := range d.Accounts {
			for _, m := range a.Models {
				tokens := m.Tokens()
				period.count(tokens)
				period.addModel(m)
				// Once they'd overflow, so does the period's worth, and none of them is given.
				costs, _ = costs.Plus(m.Costs)
				models.add(v, m, tokens, a.Account)
				if !used(m.ModelDay) {
					continue
				}
				account := accounts.of(a.Account)
				account.count(tokens)
				account.addModel(m)
				account.models.add(v, m, tokens, "")
				askers.add(v, m)
			}
		}
	}
	period.ByAccount, period.ByModel = accounts.list(p.accounts, names), models.list(names)
	period.Versions = len(period.ByModel)
	period.ByAsker, period.ByKind = askers.list(period.Worth), kindsOf(costs, period.Worth)
	return period
}

type accountTally map[string]*talliedAccount

type talliedAccount struct {
	AccountTokens
	models modelTally
}

func (t accountTally) of(id string) *talliedAccount {
	account, ok := t[id]
	if !ok {
		account = &talliedAccount{Account: id, models: modelTally{}}
		t[id] = account
	}
	return account
}

func (t accountTally) list(configured config.Accounts, names status.Namer) []AccountTokens {
	listed := make([]AccountTokens, 0, len(t))
	for _, id := range slices.SortedFunc(maps.Keys(t), byConfig(configured)) {
		account := t[id].AccountTokens
		account.AccountName = namedOf(names, id)
		account.ByModel = t[id].models.list(names)
		listed = append(listed, account)
	}
	return listed
}

func weekKey(starts time.Weekday) func(Day) (string, bool) {
	week := weekDate(starts)
	return func(d Day) (string, bool) { return week(d.Day) }
}

func weekDate(starts time.Weekday) func(date string) (string, bool) {
	return func(date string) (string, bool) {
		day, ok := dayfile.Civil(date)
		return weekOf(day, starts).Format(time.DateOnly), ok
	}
}

type modelTally map[string]*rankedModel

type rankedModel struct {
	ModelTokens
	rank int
	on   map[string]Worth
}

// A request whose body couldn't be read names no model and spent nothing.
func (t modelTally) add(v versions, m ledger.PricedModel, tokens quota.Tokens, account string) {
	if m.Model == "" || !used(m.ModelDay) {
		return
	}
	var w Worth
	w.addModel(m)
	t.worth(v, m.Model, w, tokens, account)
}

func (t modelTally) worth(v versions, model string, w Worth, tokens quota.Tokens, account string) {
	if model == "" {
		return
	}
	id, rank := v.of(model)
	ranked, ok := t[id]
	if !ok {
		ranked = &rankedModel{Model: id, rank: rank, on: make(map[string]Worth)}
		t[id] = ranked
	}
	ranked.count(tokens)
	ranked.add(w)
	if account != "" {
		on := ranked.on[account]
		on.add(w)
		ranked.on[account] = on
	}
}

func (t modelTally) list(n status.Namer) []ModelTokens {
	ranked := slices.SortedFunc(maps.Values(t), func(a, b *rankedModel) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.Model, b.Model))
	})
	listed := make([]ModelTokens, len(ranked))
	for i, model := range ranked {
		listed[i] = model.ModelTokens
		listed[i].On = model.onByWorth()
		for _, id := range listed[i].On {
			listed[i].OnLabels = append(listed[i].OnLabels, namedOf(n, id).Label)
		}
	}
	return listed
}

func (m *rankedModel) onByWorth() []string {
	if len(m.on) == 0 {
		return nil
	}
	return slices.SortedFunc(maps.Keys(m.on), func(a, b string) int {
		return cmp.Or(cmp.Compare(m.on[b].amount(), m.on[a].amount()), cmp.Compare(a, b))
	})
}
