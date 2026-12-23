package views

import (
	"iter"
	"strings"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// A RequestLine is told from its line alone, so First and a move's cost aren't known. Worth is
// never priced.
type RequestLine struct {
	RequestRow
	// Zero where the router answered the request itself.
	status.AccountName
	// In is input plus cache reads and writes, and is set only where Metered.
	In int
}

func RequestLines(lines iter.Seq[ledger.Held], n status.Namer) iter.Seq[RequestLine] {
	return func(yield func(RequestLine) bool) {
		for h := range lines {
			rec := rowRecordOf(&h.Line)
			r := RequestLine{RequestRow: lineRow(&rec, nil)}
			r.AccountName = namedOf(n, r.Account)
			if tokens, ok := rec.spend.Tokens(); ok {
				r.In = tokens.Input + tokens.CacheRead + tokens.CacheWrite
			}
			if !yield(r) {
				return
			}
		}
	}
}

// "" keeps every line. The id is matched ignoring case.
func OnAccount(lines iter.Seq[ledger.Held], account string) iter.Seq[ledger.Held] {
	if account == "" {
		return lines
	}
	return func(yield func(ledger.Held) bool) {
		for h := range lines {
			if strings.EqualFold(h.Account, account) && !yield(h) {
				return
			}
		}
	}
}
