package claude

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

const limitsPrefix = "anthropic-ratelimit-unified-"

var usageHeader = regexp.MustCompile(`^` + limitsPrefix + `(.+)-(utilization|reset|status)$`)

// Extra usage, reported like a window though it isn't one.
const overageKey = "overage"

// A window's key starts with its length, as 5h and 7d_oi do. The API may send
// others in the same form, such as grace-5h and slow-budget.
func isWindow(key string) bool {
	unit := strings.TrimLeft(key, "0123456789")
	return unit != key && (strings.HasPrefix(unit, "h") || strings.HasPrefix(unit, "d"))
}

var windowLabels = map[string]string{
	"5h":        "Session",
	"7d":        "Week",
	"7d_oi":     "Fable week",
	"7d_opus":   "Opus week",
	"7d_sonnet": "Sonnet week",
}

// Takes every window reported, so a new cap shows up without a code change.
func ParseUsage(h http.Header) quota.Usage {
	windows, overage := usageFields(h)
	var usage quota.Usage
	for key, f := range windows {
		if w, ok := parseWindow(key, f); ok {
			usage.Windows = append(usage.Windows, w)
		}
	}
	quota.Sort(usage.Windows)
	usage.Extra = parseExtra(overage)
	return usage
}

// LimitWindows reads the windows from a request ledger line's limits.
func LimitWindows(limits map[string]string) []quota.Window {
	var windows []quota.Window
	for name, utilization := range limits {
		key, ok := strings.CutSuffix(name, "-utilization")
		if !ok || !isWindow(key) {
			continue
		}
		f := fields{utilization: utilization, reset: limits[key+"-reset"], status: limits[key+"-status"]}
		if w, ok := parseWindow(key, f); ok {
			windows = append(windows, w)
		}
	}
	quota.Sort(windows)
	return windows
}

// Resets is zero if the answer didn't say.
type WindowRead struct {
	Key    string
	Use    float64
	Resets time.Time
	Held   score.Hold
}

func WindowsRead(limits map[string]string, reserve float64) []WindowRead {
	return windowsRead(LimitWindows(limits), reserve)
}

func WindowsReadOf(kept []KeptWindow, reserve float64) []WindowRead {
	windows := make([]quota.Window, len(kept))
	for i, k := range kept {
		windows[i] = k.Window()
	}
	return windowsRead(windows, reserve)
}

func windowsRead(windows []quota.Window, reserve float64) []WindowRead {
	var read []WindowRead
	for _, w := range windows {
		read = append(read, WindowRead{Key: w.Key, Use: w.Utilization, Resets: w.ResetsAt, Held: score.HoldOf(w, reserve)})
	}
	return read
}

// Small, with strings interned, for a reader holding every line.
type KeptWindow struct {
	key    unique.Handle[string]
	status unique.Handle[quota.Status]
	use    float64
	resets int64
}

func KeptWindows(limits map[string]string) []KeptWindow {
	windows := LimitWindows(limits)
	if len(windows) == 0 {
		return nil
	}
	kept := make([]KeptWindow, len(windows))
	for i, w := range windows {
		kept[i] = KeptWindow{key: unique.Make(w.Key), status: unique.Make(w.Status), use: w.Utilization, resets: w.ResetsAt.Unix()}
	}
	return kept
}

func (k KeptWindow) Window() quota.Window {
	key := k.key.Value()
	w := quota.Window{Key: key, Label: WindowLabel(key), Utilization: k.use, Status: k.status.Value()}
	if k.resets != unsaidReset {
		w.ResetsAt = time.Unix(k.resets, 0).UTC()
	}
	return w
}

// The zero time in Unix seconds.
var unsaidReset = time.Time{}.Unix()

// The stored form: short keys, zeros left out.
type storedWindow struct {
	Key    string       `json:"k,omitempty"`
	Status quota.Status `json:"s,omitempty"`
	Use    float64      `json:"u,omitzero"`
	Resets *int64       `json:"r,omitempty"`
}

func (k KeptWindow) MarshalJSON() ([]byte, error) {
	stored := storedWindow{Key: k.key.Value(), Status: k.status.Value(), Use: k.use}
	if k.resets != unsaidReset {
		stored.Resets = &k.resets
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("encode a window kept: %w", err)
	}
	return b, nil
}

func (k *KeptWindow) UnmarshalJSON(b []byte) error {
	var stored storedWindow
	if err := json.Unmarshal(b, &stored); err != nil {
		return fmt.Errorf("decode a window kept: %w", err)
	}
	*k = KeptWindow{key: unique.Make(stored.Key), status: unique.Make(stored.Status), use: stored.Use, resets: unsaidReset}
	if stored.Resets != nil {
		k.resets = *stored.Resets
	}
	return nil
}

func LimitStatus(limits map[string]string) quota.Status {
	return quota.Status(limits[strings.TrimPrefix(overallStatus, limitsPrefix)])
}

// Names are lowercased with limitsPrefix taken off; nil if there are none.
func limitsOf(h http.Header) map[string]string {
	var limits map[string]string
	for name, values := range h {
		limit := len(name) > len(limitsPrefix) && strings.EqualFold(name[:len(limitsPrefix)], limitsPrefix)
		if !limit || len(values) == 0 {
			continue
		}
		if limits == nil {
			limits = make(map[string]string)
		}
		limits[strings.ToLower(name[len(limitsPrefix):])] = values[0]
	}
	return limits
}

type fields struct {
	utilization, reset, status string
}

func (f *fields) set(field, value string) {
	switch field {
	case "utilization":
		f.utilization = value
	case "reset":
		f.reset = value
	case "status":
		f.status = value
	}
}

func usageFields(h http.Header) (windows map[string]fields, overage fields) {
	windows = make(map[string]fields)
	for name, values := range h {
		m := usageHeader.FindStringSubmatch(strings.ToLower(name))
		if m == nil || len(values) == 0 {
			continue
		}
		key, field := m[1], m[2]
		if key == overageKey {
			overage.set(field, values[0])
			continue
		}
		if !isWindow(key) {
			continue
		}
		f := windows[key]
		f.set(field, values[0])
		windows[key] = f
	}
	return windows, overage
}

func windowFields(h http.Header) map[string]fields {
	windows, _ := usageFields(h)
	return windows
}

func parseWindow(key string, f fields) (quota.Window, bool) {
	utilization, ok := parseFraction(f.utilization)
	if !ok {
		return quota.Window{}, false
	}
	return quota.Window{
		Key:         key,
		Label:       WindowLabel(key),
		Utilization: utilization,
		ResetsAt:    parseReset(f.reset),
		Status:      quota.Status(f.status),
	}, true
}

func parseExtra(f fields) quota.ExtraUsage {
	extra := quota.ExtraUsage{Status: quota.Status(f.status), ResetsAt: parseReset(f.reset)}
	if utilization, ok := parseFraction(f.utilization); ok {
		// Copied, so the heap allocation for its address, which escape analysis puts at
		// the variable's declaration, comes only with a value.
		used := utilization
		extra.Utilization = &used
	}
	return extra
}

func parseFraction(value string) (float64, bool) {
	if value == "" {
		return 0, false
	}
	fraction, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(fraction) || math.IsInf(fraction, 0) {
		return 0, false
	}
	return fraction, true
}

// A missing value, as every answer without extra usage gives for overage, skips
// strconv, which allocates its error on every answer's path.
func parseReset(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

const organizationHeader = "anthropic-organization-id"

func organizationOf(h http.Header) string {
	return h.Get(organizationHeader)
}

func WindowLabel(key string) string {
	if label, ok := windowLabels[key]; ok {
		return label
	}
	return key
}
