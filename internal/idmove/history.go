package idmove

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

func historyIn(stateDir string, now func() time.Time) History {
	files := readings.Files(readings.Dir(stateDir), logger)
	return History{
		Ledger:   ledger.Open(ledger.Dir(stateDir), dayfile.Forever, now, ledger.HistoryIn(files), ledger.Caps{}, logger),
		Readings: files,
		Events:   events.Files(ledger.Dir(stateDir), logger),
	}
}

// The readings history goes first, as the ledger's summaries read it.
func rewriteHistory(ctx context.Context, h History, rename ledger.Renaming, step string, stopped func(string) error) error {
	for _, kind := range []struct {
		files *dayfile.Files
		names names
	}{{h.Readings, readingNames}, {h.Events, eventNames}} {
		if !kind.names.rewrittenBy(rename) {
			continue
		}
		if err := rewriteAll(ctx, kind.files, rewritingLines(kind.names, rename), step, stopped); err != nil {
			return err
		}
	}
	dates, err := ledgerDates(h.Ledger)
	if err != nil {
		return err
	}
	for _, date := range dates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := h.Ledger.RenameDay(date, rewritingLines(lineNames, rename), rename); err != nil {
			return err
		}
		if err := stopped(step + h.Ledger.Files().Name + " " + date); err != nil {
			return err
		}
	}
	return nil
}

func rewriteAll(ctx context.Context, files *dayfile.Files, line func([]byte) []byte, step string, stopped func(string) error) error {
	dates, err := files.All()
	if err != nil {
		return fmt.Errorf("move the %s: %w", files.Name, err)
	}
	for _, date := range dates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := files.Rewrite(date, line); err != nil {
			return err
		}
		if err := stopped(step + files.Name + " " + date); err != nil {
			return err
		}
	}
	return nil
}

func HoldsHistory(stateDir string) (bool, error) {
	for _, files := range []*dayfile.Files{
		ledger.Files(ledger.Dir(stateDir), logger), events.Files(ledger.Dir(stateDir), logger), readings.Files(readings.Dir(stateDir), logger),
	} {
		dates, err := files.All()
		if err != nil || len(dates) > 0 {
			return len(dates) > 0, err
		}
	}
	summarised, err := ledger.SummaryDates(ledger.Dir(stateDir))
	return len(summarised) > 0, err
}

func ledgerDates(l *ledger.Ledger) ([]string, error) {
	lined, err := l.Files().All()
	if err != nil {
		return nil, fmt.Errorf("move the request ledger: %w", err)
	}
	summarised, err := ledger.SummaryDates(l.Files().Dir)
	if err != nil {
		return nil, fmt.Errorf("move the request ledger: %w", err)
	}
	return sortedOnce(append(lined, summarised...)), nil
}

func rewritingLines(n names, rename ledger.Renaming) func([]byte) []byte {
	pools := names{values: n.pools}
	return func(line []byte) []byte {
		if rename.Account != nil {
			line, _ = n.renamed(line, rename.Account)
		}
		if rename.Pool != nil {
			line, _ = pools.renamed(line, rename.Pool)
		}
		if rename.Unpooled != "" {
			line, _ = n.pool.pooled(line, rename.Unpooled)
		}
		return line
	}
}

func readClock(now func() time.Time) time.Time {
	if now == nil {
		return time.Now()
	}
	return now()
}

func drawnFrom(r io.Reader) io.Reader {
	if r == nil {
		return rand.Reader
	}
	return r
}

func markDone(stateDir, name string, at time.Time) error {
	return atomicfile.Write(filepath.Join(stateDir, name), []byte(at.UTC().Format(time.RFC3339)+"\n"), 0o600)
}
