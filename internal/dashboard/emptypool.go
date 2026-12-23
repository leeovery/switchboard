package dashboard

import "github.com/leeovery/switchboard/internal/prose"

const emptyIndent = 2

func (f Frame) emptyPool(c *canvas) {
	if !f.Pool.Empty() {
		return
	}
	waiting := 0
	if f.Pool.Waiting() {
		waiting = f.Pool.Accounts
	}
	y, last := f.statusRow()+2, f.Height-underView
	for i, paragraph := range prose.EmptyPool(f.Pool.Label, f.Pool.ID, f.Pool.Dirs, waiting) {
		if i > 0 {
			y++
		}
		for _, said := range paragraph {
			for _, row := range (line{{said, mutedInk}}).wrap(f.edge() - emptyIndent) {
				if y > last {
					return
				}
				c.line(emptyIndent, y, row)
				y++
			}
		}
	}
}
