package ledger

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

// A request's usage decoded once, so a view needn't hold the raw JSON. Each call must give exactly
// what the Line's own gives. The zero value is a request with no usage that never went upstream.
type Spend struct {
	// The bill of all its usage, even a quota check's: worthy leaves that out.
	all bill
	// written are all the cache's writes, brokenDown those the usage gives a lifetime for.
	written, brokenDown int64
	// costly is whether the usage holds a count that costs anything.
	decoded, costly, check, unmetered bool
	// nil for nearly every usage.
	odd *oddSpend
}

// For a usage whose tokens or cache writes can't be worked out from its bill: a count named in
// capitals, which encoding/json matches to the API's name, or one whose own name is a path within
// cache_creation.
type oddSpend struct {
	tokens quota.Tokens
	writes bill
}

func SpendOf(l *Line) Spend {
	held := countsOf(l.Usage)
	s := Spend{all: billOf(held), brokenDown: held.total(cacheTTLs), costly: held.costly(), check: l.Kind == KindCheck, unmetered: l.unmetered()}
	s.written, _ = held[cacheWrites].(int64)
	var tokens quota.Tokens
	tokens, s.decoded = tokensIn(l.Usage)
	if writes := billOf(held.only(cacheWrites, cacheTTLs)); tokens != s.plainTokens() || !writes.same(s.plainWrites()) {
		s.odd = &oddSpend{tokens: tokens, writes: writes}
	}
	return s
}

// What nearly every usage's tokens are, worked out from its bill.
func (s Spend) plainTokens() quota.Tokens {
	if !s.decoded {
		return quota.Tokens{}
	}
	return quota.Tokens{
		Input: int(s.all.charged[chargeInput]), Output: int(s.all.charged[chargeOutput]),
		CacheRead: int(s.all.charged[chargeRead]), CacheWrite: int(s.written),
	}
}

// What nearly every usage's cache writes are, worked out from its bill.
func (s Spend) plainWrites() bill {
	var writes bill
	writes.charged[chargeWrite5m], writes.charged[chargeWrite1h] = s.all.charged[chargeWrite5m], s.all.charged[chargeWrite1h]
	for _, path := range s.all.unpriced {
		if ofCacheWrites(path) {
			writes.unpriced = append(writes.unpriced, path)
		}
	}
	return writes
}

func ofCacheWrites(path string) bool {
	return path == cacheWrites || path == cacheTTLs || strings.HasPrefix(path, cacheWrites+".") || strings.HasPrefix(path, cacheTTLs+".")
}

func (s Spend) Tokens() (quota.Tokens, bool) {
	if s.odd != nil {
		return s.odd.tokens, s.decoded
	}
	return s.plainTokens(), s.decoded
}

func (s Spend) CacheLife() (time.Duration, bool) {
	short := s.all.charged[chargeWrite5m]
	if s.odd != nil {
		short = s.odd.writes.charged[chargeWrite5m]
	}
	return cacheLife(s.written, s.brokenDown, short)
}

func (s Spend) cacheWrites() bill {
	if s.odd != nil {
		return s.odd.writes
	}
	return s.plainWrites()
}

// A quota check's usage isn't priced.
func (s Spend) worthy() Spend {
	if s.check {
		return Spend{}
	}
	return s
}

func (t Table) SummedSpend(model, geo string, s Spend, date string) (Worth, bool) {
	return t.summedOf(spentOf(model, geo, s), date)
}

func (t Table) CacheWriteSpend(model, geo string, s Spend, date string) (Worth, bool) {
	return t.priced(model, geo, s.cacheWrites(), s.unmetered, date)
}

func (t Table) RewriteSpend(model, geo string, s Spend, life time.Duration, date string) (Picodollars, bool) {
	tokens, metered := s.Tokens()
	return t.rewrite(model, geo, tokens, metered, life, date)
}
