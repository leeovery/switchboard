package ledger

import (
	"encoding/json"
	"fmt"
	"hash/maphash"

	"github.com/leeovery/switchboard/internal/quota"
)

// The keys are stored in files, so never rename one, and give a new charge a key of its own. It
// holds counts, never a price.
type storedSpend struct {
	storedBill
	Written    int64      `json:"w,omitzero"`
	BrokenDown int64      `json:"b,omitzero"`
	Decoded    bool       `json:"d,omitzero"`
	Costly     bool       `json:"c,omitzero"`
	Check      bool       `json:"q,omitzero"`
	Unmetered  bool       `json:"n,omitzero"`
	Odd        *storedOdd `json:"x,omitempty"`
}

type storedBill struct {
	Input     int64    `json:"i,omitzero"`
	Write5m   int64    `json:"5m,omitzero"`
	Write1h   int64    `json:"1h,omitzero"`
	Read      int64    `json:"r,omitzero"`
	Output    int64    `json:"o,omitzero"`
	WebSearch int64    `json:"s,omitzero"`
	Unpriced  []string `json:"u,omitempty"`
}

type storedOdd struct {
	Input      int        `json:"i,omitzero"`
	Output     int        `json:"o,omitzero"`
	CacheRead  int        `json:"r,omitzero"`
	CacheWrite int        `json:"w,omitzero"`
	Writes     storedBill `json:"b,omitzero"`
}

func (s Spend) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(storedSpendOf(s))
	if err != nil {
		return nil, fmt.Errorf("encode a spend: %w", err)
	}
	return b, nil
}

func (s *Spend) UnmarshalJSON(b []byte) error {
	var stored storedSpend
	if err := json.Unmarshal(b, &stored); err != nil {
		return fmt.Errorf("decode a spend: %w", err)
	}
	*s = stored.spend()
	return nil
}

// Two spends sum alike only if stored alike, but for a chance of one in 2^64. Sums compare only
// under one seed.
func (s Spend) Sum(seed maphash.Seed) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	maphash.WriteComparable(&h, struct {
		written, brokenDown                      int64
		decoded, costly, check, unmetered, isOdd bool
	}{s.written, s.brokenDown, s.decoded, s.costly, s.check, s.unmetered, s.odd != nil})
	s.all.summed(&h)
	if s.odd != nil {
		maphash.WriteComparable(&h, s.odd.tokens)
		s.odd.writes.summed(&h)
	}
	return h.Sum64()
}

func (b bill) summed(h *maphash.Hash) {
	maphash.WriteComparable(h, struct {
		charged  [charges]int64
		unpriced int
	}{b.charged, len(b.unpriced)})
	for _, path := range b.unpriced {
		maphash.WriteComparable(h, path)
	}
}

func storedSpendOf(s Spend) storedSpend {
	stored := storedSpend{
		storedBill: storedBillOf(s.all), Written: s.written, BrokenDown: s.brokenDown,
		Decoded: s.decoded, Costly: s.costly, Check: s.check, Unmetered: s.unmetered,
	}
	if s.odd != nil {
		t := s.odd.tokens
		stored.Odd = &storedOdd{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, Writes: storedBillOf(s.odd.writes)}
	}
	return stored
}

func (s storedSpend) spend() Spend {
	spend := Spend{
		all: s.bill(), written: s.Written, brokenDown: s.BrokenDown,
		decoded: s.Decoded, costly: s.Costly, check: s.Check, unmetered: s.Unmetered,
	}
	if o := s.Odd; o != nil {
		tokens := quota.Tokens{Input: o.Input, Output: o.Output, CacheRead: o.CacheRead, CacheWrite: o.CacheWrite}
		spend.odd = &oddSpend{tokens: tokens, writes: o.Writes.bill()}
	}
	return spend
}

// A seventh charge fails to compile here until storedBill and Costs name it too.
var _ = [1]int{}[charges-6]

func storedBillOf(b bill) storedBill {
	c := b.charged
	return storedBill{
		Input: c[chargeInput], Write5m: c[chargeWrite5m], Write1h: c[chargeWrite1h], Read: c[chargeRead], Output: c[chargeOutput], WebSearch: c[chargeWebSearch],
		Unpriced: b.unpriced,
	}
}

func (s storedBill) bill() bill {
	b := bill{charged: [charges]int64{
		chargeInput: s.Input, chargeWrite5m: s.Write5m, chargeWrite1h: s.Write1h, chargeRead: s.Read, chargeOutput: s.Output, chargeWebSearch: s.WebSearch,
	}}
	if len(s.Unpriced) > 0 {
		b.unpriced = s.Unpriced
	}
	return b
}

// Its keys are stored in files: never rename one.
type storedSpentGroup struct {
	Model string `json:"m,omitzero"`
	Geo   string `json:"g,omitzero"`
	storedBill
	Costly    bool `json:"c,omitzero"`
	Unmetered bool `json:"n,omitzero"`
}

func (sp Spent) MarshalJSON() ([]byte, error) {
	stored := make([]storedSpentGroup, len(sp.groups))
	for i, g := range sp.groups {
		stored[i] = storedSpentGroup{Model: g.model, Geo: g.geo, storedBill: storedBillOf(g.billed), Costly: g.costly, Unmetered: g.unmetered}
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("encode a spent: %w", err)
	}
	return b, nil
}

// Groups are taken in as Add takes them, so the order in the file doesn't matter.
func (sp *Spent) UnmarshalJSON(b []byte) error {
	var stored []storedSpentGroup
	if err := json.Unmarshal(b, &stored); err != nil {
		return fmt.Errorf("decode a spent: %w", err)
	}
	*sp = Spent{}
	for _, g := range stored {
		sp.with(spentGroup{model: g.Model, geo: g.Geo, billed: g.bill(), costly: g.Costly, unmetered: g.Unmetered})
	}
	return nil
}
