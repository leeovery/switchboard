package dashboard

import "time"

func (f Frame) logTargets(now time.Time) []Target {
	p := f.Log
	if !p.Read {
		return nil
	}
	lines, s, rows := p.lines(), p.stand(), f.LogRows()
	first, last := p.window(lines, s, rows)
	var targets []Target
	for i := first; i <= last; i++ {
		if lines.at(i).choosable() {
			targets = append(targets, Target{X: 0, Y: f.top() + 1 + i - first, Width: f.Width, On: OnRow, Row: i})
		}
	}
	if x, width, ok := p.freshAt(rows, f.Width, now); ok {
		targets = append(targets, Target{X: x, Y: f.stateRow(), Width: width, On: OnPress, Key: "end"})
	}
	return targets
}

func (p LogPage) freshAt(rows, width int, now time.Time) (x, cells int, ok bool) {
	s := p.state(rows)
	if p.Finding.Open || s.standing != logPaused || s.fresh == 0 {
		return 0, 0, false
	}
	if _, kept := s.said(now); kept.width() > width {
		return 0, 0, false
	}
	return s.pausedSaid(now).width() + headingGap, s.freshSaid().width(), true
}

func (p LogPage) Showing(v LogView) LogPage {
	if v == LogRequests || v == LogEvents {
		p.Shown = v
	}
	return p
}

func (p LogPage) Lit(at int) bool {
	lit, ok := p.lit(p.lines(), p.stand())
	return ok && lit == at
}

func (p LogPage) ChoseLine(at, rows int) LogPage {
	lines, s, rows := p.lines(), p.stand(), placedRows(rows)
	if at < 0 || at >= lines.len() || !lines.at(at).choosable() {
		return p
	}
	if !s.paused {
		s = p.pausedAt(lines, rows)
	}
	return p.standing(p.choosing(lines, s, at, rows))
}
