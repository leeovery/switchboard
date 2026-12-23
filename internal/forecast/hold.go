package forecast

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

const (
	holdTau   = 7 * 24 * time.Hour
	holdKnown = 24 * time.Hour
	holdBins  = 7
)

// The last bin has no end. Each edge but the first is a point of the curve.
var holdEdges = [holdBins]time.Duration{
	0, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 48 * time.Hour,
}

// Hold is the hold curve: the share of an account's use still on it so long on,
// as its sessions stay. The zero Hold has no answers and is the default curve.
type Hold struct {
	// In the bins of holdEdges, decayed to at.
	weights [holdBins]float64
	at      time.Time
	first   time.Time
}

type Point struct {
	After time.Duration
	Share float64
}

// Weight is an answer's tokens weighed by the price ratios every model shares.
func Weight(input, output, cacheWrite, cacheRead int64) float64 {
	return float64(input) + 5*float64(output) + 1.25*float64(cacheWrite) + 0.1*float64(cacheRead)
}

// Answered counts an answer earlier than the last as at the last.
func (h Hold) Answered(weight float64, onAccount time.Duration, at time.Time) Hold {
	if !countable(weight) {
		return h
	}
	if h.first.IsZero() {
		h.first = at
	}
	at = score.Later(at, h.at)
	factor := decay(at.Sub(h.at), holdTau)
	for i := range h.weights {
		h.weights[i] *= factor
	}
	h.weights[binOf(onAccount)] += weight
	h.at = at
	return h
}

func binOf(onAccount time.Duration) int {
	for i := holdBins - 1; i > 0; i-- {
		if onAccount >= holdEdges[i] {
			return i
		}
	}
	return 0
}

// Learning reports whether h still gives the default curve at at.
func (h Hold) Learning(at time.Time) bool {
	return h.first.IsZero() || at.Sub(h.first) < holdKnown || h.total() <= 0
}

func (h Hold) total() float64 {
	var total float64
	for _, w := range h.weights {
		total += w
	}
	return total
}

func (h Hold) Points(at time.Time) []Point {
	if h.Learning(at) {
		return defaultPoints()
	}
	total := h.total()
	points := make([]Point, holdBins-1)
	var held float64
	for i := holdBins - 1; i > 0; i-- {
		held += h.weights[i]
		points[i-1] = Point{After: holdEdges[i], Share: held / total}
	}
	return points
}

// Curve is 1 at zero, linear between the points, and falls to 0 at twice the
// last one's hours. With no point after zero, it's the default curve.
func Curve(points []Point) func(after time.Duration) float64 {
	knots := slices.DeleteFunc(slices.Clone(points), func(p Point) bool { return p.After <= 0 })
	if len(knots) == 0 {
		knots = defaultPoints()
	}
	slices.SortStableFunc(knots, func(a, b Point) int { return cmp.Compare(a.After, b.After) })
	knots = append(knots, Point{After: 2 * knots[len(knots)-1].After})
	return func(after time.Duration) float64 {
		from := Point{Share: 1}
		for _, to := range knots {
			if after <= to.After {
				return between(from, to, after)
			}
			from = to
		}
		return 0
	}
}

func between(from, to Point, after time.Duration) float64 {
	if to.After <= from.After {
		return to.Share
	}
	if after <= from.After {
		return from.Share
	}
	return from.Share + (to.Share-from.Share)*float64(after-from.After)/float64(to.After-from.After)
}

// All use stays on its account, so a wrong forecast errs to an early run-out
// rather than room that isn't there.
func defaultPoints() []Point {
	points := make([]Point, holdBins-1)
	for i, after := range holdEdges[1:] {
		points[i] = Point{After: after, Share: 1}
	}
	return points
}

type storedHold struct {
	Weights     []float64 `json:"weights"`
	WeighedAt   time.Time `json:"weighed_at,omitzero"`
	FirstAnswer time.Time `json:"first_answer,omitzero"`
}

func (h Hold) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(storedHold{Weights: h.weights[:], WeighedAt: h.at, FirstAnswer: h.first})
	if err != nil {
		return nil, fmt.Errorf("encode a hold curve: %w", err)
	}
	return b, nil
}

func (h *Hold) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var stored storedHold
	err := json.Unmarshal(b, &stored)
	if _, malformed := errors.AsType[*json.SyntaxError](err); malformed {
		return fmt.Errorf("decode a hold curve: %w", err)
	}
	// Refusing a curve it can't read would set aside the whole state file it's
	// in; read as none, it's rebuilt from the answers that come next.
	if err != nil || len(stored.Weights) != holdBins || stored.WeighedAt.IsZero() || stored.FirstAnswer.IsZero() {
		*h = Hold{}
		return nil
	}
	*h = Hold{weights: [holdBins]float64(stored.Weights), at: stored.WeighedAt, first: stored.FirstAnswer}
	return nil
}
