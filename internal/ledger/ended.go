package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Ended hands take each request that ended from from on, the last filed first. take is given only
// what Request prices, whose it was and when, and is called until ctx ends. A day already
// compressed is passed over.
func (l *Ledger) Ended(ctx context.Context, from, now time.Time, take func(*Line)) {
	decode := pricedSince(from.Add(-longestRequest))
	for _, date := range slices.Backward(dayfile.Dates(from, now)) {
		_, unread, _, err := dayfile.ReadBack(l.days.files, date, decode, func(line *Line) bool {
			if line != nil && !line.EndedAt().Before(from) {
				take(line)
			}
			return ctx.Err() == nil
		})
		if unread > 0 {
			l.days.logger.Warn("request ledger lines unread", "day", date, "lines", unread)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			l.days.logger.Warn("can't read the request ledger", "day", date, "error", err)
		}
	}
}

// Longer than any request takes to end.
const longestRequest = time.Hour

// A day's file is read to its start, as an import can file any number of older lines after newer
// ones, so an earlier line isn't decoded, and comes back nil.
func pricedSince(from time.Time) func(data []byte) (*Line, bool) {
	return func(data []byte) (*Line, bool) {
		if at, ok := startsWithTime(data); ok && at.Before(from) {
			return nil, true
		}
		line, ok := pricedIn(data)
		return &line, ok
	}
}

// Each line is written with when its request arrived first.
func startsWithTime(data []byte) (time.Time, bool) {
	rest, starts := bytes.CutPrefix(data, []byte(`{"at":"`))
	stamp, _, ends := bytes.Cut(rest, []byte(`"`))
	var at time.Time
	if !starts || !ends || at.UnmarshalText(stamp) != nil {
		return time.Time{}, false
	}
	return at, true
}

// In half the time lineIn takes, which decodes the whole line.
func pricedIn(data []byte) (Line, bool) {
	var of struct {
		At       time.Time `json:"at"`
		Kind     string    `json:"kind"`
		Session  string    `json:"session"`
		Name     string    `json:"name"`
		Model    string    `json:"model"`
		Pool     string    `json:"pool"`
		Account  string    `json:"account"`
		Attempts int       `json:"attempts"`
		TotalMS  int64     `json:"total_ms"`
		AgentID  string    `json:"agent_id"`
		Shape    struct {
			InferenceGeo string `json:"inference_geo"`
		} `json:"shape"`
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(data, &of) != nil {
		return Line{}, false
	}
	return Line{
		At: of.At, Kind: of.Kind, Session: of.Session, Name: of.Name, Model: of.Model, Pool: of.Pool, Account: of.Account, Attempts: of.Attempts, TotalMS: of.TotalMS,
		AgentID: of.AgentID, Shape: Shape{InferenceGeo: of.Shape.InferenceGeo}, Usage: of.Usage,
	}, true
}
