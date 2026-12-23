package claude

import "slices"

// Probing stops at the first model that answers: the API 529s particular
// account/model pairs, which once cost the Fable window, and models retire.
type family struct {
	label string
	// Unread, its probe failed.
	window string
	models []string
}

// Haiku reports the account-wide windows; it's probed for the week, as some
// plans have no session. Fable's weekly cap is reported only on Fable requests,
// and a new Fable goes at the head of its family.
//
// No Opus family: the 7d_opus cap is gone (verified 2026-09-01, no Opus model
// reports it on any account). Windows are read generically, so it would show up
// if it came back on a probed model.
var families = []family{
	{label: "Haiku", window: WeekWindow, models: []string{"claude-haiku-4-5-20251001", "claude-haiku-5-5"}},
	{label: "Fable", window: "7d_oi", models: []string{"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5"}},
}

type ModelWindow struct {
	// Name as Fable, Key as 7d_oi.
	Name, Key string
}

func ModelWindows() []ModelWindow {
	var windows []ModelWindow
	for _, f := range families {
		if !slices.Contains(SharedWindows(), f.window) {
			windows = append(windows, ModelWindow{Name: f.label, Key: f.window})
		}
	}
	return windows
}
