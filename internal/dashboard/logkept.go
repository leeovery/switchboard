package dashboard

import "github.com/leeovery/switchboard/internal/theme"

// The zero value shows the columns shown at first.
type LogTicks struct {
	toggled uint32
}

const logShownAtFirst = (1<<LogWorth - 1) | 1<<LogStopped | 1<<LogRouting

func (t LogTicks) Shows(c LogColumn) bool {
	return c == LogAt || (logShownAtFirst^t.toggled)&(1<<c) != 0
}

func (t LogTicks) Toggled(c LogColumn) LogTicks {
	if c == LogAt {
		return t
	}
	return LogTicks{toggled: t.toggled ^ 1<<c}
}

// Count leaves at out.
func (t LogTicks) Count() int {
	return len(t.shown()) - 1
}

func (t LogTicks) shown() []LogColumn {
	var shown []LogColumn
	for _, c := range EveryLogColumn() {
		if t.Shows(c) {
			shown = append(shown, c)
		}
	}
	return shown
}

// Names it doesn't know, as a later switchboard may write, are left out.
func LogKept(kept theme.LogPrefs) LogTicks {
	if kept.Columns == nil {
		return LogTicks{}
	}
	var shown uint32
	for _, c := range EveryLogColumn() {
		for _, name := range kept.Columns {
			if name == c.Name() {
				shown |= 1 << c
			}
		}
	}
	return LogTicks{toggled: (shown ^ logShownAtFirst) &^ (1 << LogAt)}
}

// Nothing for the columns shown at first, so a later switchboard's own defaults apply. Otherwise
// never nil, which would read as those.
func (t LogTicks) Kept() theme.LogPrefs {
	if t == (LogTicks{}) {
		return theme.LogPrefs{}
	}
	names := []string{}
	for _, c := range t.shown()[1:] {
		names = append(names, c.Name())
	}
	return theme.LogPrefs{Columns: names}
}
