package dashboard

import "slices"

func (s AccountsShown) Showing(i int) (AccountsShown, bool) {
	drawn := s.views()
	if i < 0 || i >= len(drawn) || drawn[i] == s.View() {
		return s, false
	}
	s.Shown = drawn[i]
	return s, true
}

func (s AccountsShown) Turned(by int) (AccountsShown, bool) {
	drawn := s.views()
	return s.Showing(round(slices.Index(drawn, s.View())+by, len(drawn)))
}

func (s AccountsShown) Cycled() (AccountsShown, bool) {
	if s.View() != AccountsTokens {
		return s, false
	}
	s.TokensSplit = TokensSplit(round(int(s.TokensSplit)+1, len(tokensSplitNames)))
	return s, true
}

func (s AccountsShown) Split() string {
	if s.View() != AccountsTokens {
		return ""
	}
	return tokensSplitWords[s.TokensSplit]
}

func (s AccountsShown) Moved(by int, running []string) (AccountsShown, bool) {
	switch {
	case s.View() == AccountsCompare:
		return s.focusing(by)
	case s.View() != AccountsDetail || s.Alone() || by > 0 && len(running) == 0:
		return s, false
	}
	in := by > 0
	changed := s.InSessions != in
	s.InSessions = in
	if in {
		s.Selected = s.Selection(running)
	}
	return s, changed
}

func (s AccountsShown) focusing(by int) (AccountsShown, bool) {
	if len(s.Accounts) == 0 {
		return s, false
	}
	columns := append(s.Accounts.IDs(), "")
	i := slices.Index(columns, s.Focus) + by
	switch {
	case !s.Focused && by > 0:
		i = s.First
	case !s.Focused:
		i = len(columns) - 1
	}
	i = min(max(i, 0), len(columns)-1)
	changed := !s.Focused || columns[i] != s.Focus
	s.Focused, s.Focus = true, columns[i]
	return s, changed
}

func (s AccountsShown) FocusedOn(id string) AccountsShown {
	switch {
	case s.View() != AccountsCompare, len(s.Accounts) == 0:
	case s.Focused && s.Focus == id:
		s, _ = s.Opened()
	default:
		s.Focused, s.Focus = true, id
	}
	return s
}

func (s AccountsShown) Opened() (AccountsShown, bool) {
	if s.View() != AccountsCompare || !s.Focused {
		return s, false
	}
	s.Shown = AccountsDetail
	return s.chose(s.Focus), true
}

func (s AccountsShown) Opens(running []string) bool {
	switch s.View() {
	case AccountsCompare:
		_, opened := s.Opened()
		return opened
	case AccountsTokens:
		return false
	}
	return s.Selection(running) != ""
}

func (s AccountsShown) Unfocused() (AccountsShown, bool) {
	if s.View() != AccountsCompare || !s.Focused {
		return s, false
	}
	s.Focused, s.Focus = false, ""
	return s, true
}

func (s AccountsShown) Choosing(by int, running []string) (AccountsShown, bool) {
	switch {
	case s.View() != AccountsDetail:
		return s, false
	case s.sessionsFocused():
		return s.selecting(by, running)
	}
	listed := s.listed()
	chosen := listed[min(max(slices.Index(listed, s.Chosen)+by, 0), len(listed)-1)]
	return s.chose(chosen), chosen != s.Chosen
}

func (s AccountsShown) sessionsFocused() bool {
	return s.InSessions || s.Alone()
}

func (s AccountsShown) ChosenOn(id string) AccountsShown {
	if s.View() != AccountsDetail || s.Alone() {
		return s
	}
	return s.chose(id)
}

func (s AccountsShown) chose(id string) AccountsShown {
	if id != s.Chosen {
		s.Selected = ""
	}
	s.Chosen, s.InSessions = id, false
	return s
}

func (s AccountsShown) listed() []string {
	return append([]string{""}, s.Accounts.IDs()...)
}

// Selected is set even at an end, where it may have been "": it must stay with
// the session as they reorder.
func (s AccountsShown) selecting(by int, running []string) (AccountsShown, bool) {
	from := s.Selection(running)
	if from == "" {
		return s, false
	}
	was := s.Selected
	s.Selected = running[min(max(slices.Index(running, from)+by, 0), len(running)-1)]
	return s, s.Selected != was
}

func (s AccountsShown) SelectedOn(id string) AccountsShown {
	if s.View() == AccountsDetail {
		s.Selected, s.InSessions = id, !s.Alone()
	}
	return s
}

func (s AccountsShown) Selection(running []string) string {
	switch {
	case slices.Contains(running, s.Selected):
		return s.Selected
	case len(running) > 0:
		return running[0]
	}
	return ""
}

func (s AccountsShown) Following(was, is []string) AccountsShown {
	switch {
	case len(is) == 0:
		s.InSessions, s.Selected = false, ""
	case s.Selected != "" && !slices.Contains(is, s.Selected):
		s.Selected = inItsPlace(was, is, s.Selected)
	}
	return s
}

func inItsPlace(was, is []string, ended string) string {
	at := slices.Index(was, ended)
	if at < 0 {
		return is[0]
	}
	if next := slices.IndexFunc(was[at+1:], func(id string) bool { return slices.Contains(is, id) }); next >= 0 {
		return was[at+1+next]
	}
	return is[len(is)-1]
}
