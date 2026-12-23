package views

import (
	"context"
	"fmt"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Digests are the views' ledger.Digester. They open no file: the ledger hands
// them every line they fold.
type Digests struct{}

func (Digests) Version() int {
	return DigestVersion
}

func (Digests) Builder() ledger.DigestBuilder {
	return &dayDigest{answers: make(takenAnswers)}
}

// RowsVersion is the version of a day head's side and rows. Bump it when
// either is stored, or means, otherwise: a head of another version doesn't
// stand, and the day's lines are read instead.
const RowsVersion = 7

func (Digests) RowsVersion() int {
	return RowsVersion
}

func (Digests) Day() ledger.DayBuilder {
	return &dayBuild{sessions: newDaySessions(true), read: countedOnceOf(0)}
}

// The ledger gives every line of the day in Day's order, so reading the side or
// rows gives exactly what reading the lines would.
type dayBuild struct {
	sessions daySessions
	read     *countedOnce
	rows     rowsBuild
}

func (b *dayBuild) Take(l ledger.Line) {
	rec := lineRecordOf(&l)
	b.sessions.take(&rec, b.read)
	b.rows.take(&rec)
}

func (b *dayBuild) Built() (ledger.DayBuilt, error) {
	chunks, err := b.rows.built()
	if err != nil {
		return ledger.DayBuilt{}, err
	}
	side, err := daySideOf(b.sessions.folded())
	if err != nil {
		return ledger.DayBuilt{}, err
	}
	return ledger.DayBuilt{Side: side, Chunks: chunks}, nil
}

type dayDigest struct {
	answers takenAnswers
}

func (b *dayDigest) Take(date string, l ledger.Line) {
	b.answers.take(date, l)
}

// Digest leaves out a session if its base won't restore or its page can't take
// the days after it, and one with a request that arrived after the day, as a
// change of time zone files one.
func (b *dayDigest) Digest(ctx context.Context, day ledger.DigestDay) (map[string]ledger.Folded, error) {
	d, answers := LedgerDay{Start: day.Start, Date: day.Date}, b.answers.in(day.In)
	folded := make(map[string]ledger.Folded, len(day.Sessions))
	for id, from := range day.Sessions {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("digest the sessions of %s: %w", day.Date, err)
		}
		// A session left out is read whole from its lines, so nothing is lost.
		if f, err := foldedAsOf(id, from, answers, d); err == nil {
			folded[id] = f
		}
	}
	return folded, nil
}

// Nothing priced is stored, so the built-in table prices it, whatever the
// config's.
func foldedAsOf(id string, from ledger.SessionFrom, answers takenAnswers, d LedgerDay) (ledger.Folded, error) {
	s, base, err := heldResting(id, from, answers, ledger.Pricing, d, endOfDay(d), pageToFold)
	if err != nil {
		return ledger.Folded{}, err
	}
	return s.folded(base)
}
