package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// Ended hands take each request that ended from from on, the last filed first, reading no further
// back than that. take is given only what Request prices, whose it was and when, and is called
// until ctx ends. A day already compressed is passed over.
func (l *Ledger) Ended(ctx context.Context, from, now time.Time, take func(*Line)) {
	for _, date := range slices.Backward(dayfile.Dates(from, now)) {
		run := 0
		_, unread, _, err := dayfile.ReadBack(l.days.files, date, pricedIn, func(line Line) bool {
			if line.EndedAt().Before(from) {
				run++
			} else {
				run = 0
				take(&line)
			}
			return run < stopRun && ctx.Err() == nil
		})
		if unread > 0 {
			l.days.logger.Warn("request ledger lines unread", "day", date, "lines", unread)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			l.days.logger.Warn("can't read the request ledger", "day", date, "error", err)
		}
	}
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
		At: of.At, Kind: of.Kind, Session: of.Session, Name: of.Name, Model: of.Model, Pool: of.Pool, Attempts: of.Attempts, TotalMS: of.TotalMS,
		AgentID: of.AgentID, Shape: Shape{InferenceGeo: of.Shape.InferenceGeo}, Usage: of.Usage,
	}, true
}
