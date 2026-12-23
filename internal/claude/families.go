package claude

import "slices"

// family is a set of models that report the same windows, in the order
// they're tried. Probing stops at the first model that answers, so a model
// the API won't serve one account (it 529s particular account/model pairs,
// which once cost the Fable window), or has retired, falls back to the next
// instead of losing the window.
type family struct {
	label string
	// window is the one the family is probed for: unread, its probe failed.
	window string
	models []string
}

// families are the probes that make up an account's usage. The first is the
// base: Haiku reports the account-wide windows. It's probed for the week, as
// some plans have no session. Fable's weekly cap is reported only on Fable
// requests, and a new Fable goes at the head of its family.
//
// There is no Opus family: the 7d_opus cap is gone (verified 2026-09-01: no
// Opus model reports it on any account), so probing for it would spend a
// request for nothing. Windows are read generically, so were it to come back
// on a model already probed, it would show up on its own.
var families = []family{
	{label: "Haiku", window: WeekWindow, models: []string{"claude-haiku-4-5-20251001", "claude-haiku-5-5"}},
	{label: "Fable", window: "7d_oi", models: []string{"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5"}},
}

// ModelWindow is a window only one model family's models report, as Fable's
// week is.
type ModelWindow struct {
	// Name is the family's, as Fable, and Key the window's, as 7d_oi.
	Name, Key string
}

// ModelWindows are the windows only one model family reports, a family at a
// time: known before any account is read, as usage's flags must be.
func ModelWindows() []ModelWindow {
	var windows []ModelWindow
	for _, f := range families {
		if !slices.Contains(SharedWindows(), f.window) {
			windows = append(windows, ModelWindow{Name: f.label, Key: f.window})
		}
	}
	return windows
}
