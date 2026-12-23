package dashboard

func (cp compared) turnedWeeks(c *canvas, y int, l turnedLayout, columns []compareColumn) int {
	cp.weeksHead(c, y, y+partsApart)
	b := bandsIn(turnedNameAt, l.at-turnedNameAt, cp.f.edge())
	top := y + partsApart
	for i, col := range columns {
		band := weekBand{
			name:  turnedName(col, l.names),
			peaks: col.row.Reached,
			facts: col.row.Reaching,
			capAt: capKept(col.account, !col.all && col.known),
		}
		b.draw(c, cp.f.Look, top+i*bandHeight, band)
	}
	b.more(c, top+bandRows, len(cp.page.Reach))
	return top + len(columns)*bandHeight - 1
}

func (cp compared) turnedWorth(c *canvas, y int, l turnedLayout, columns []compareColumn) int {
	cells := cp.f.edge() - l.at
	fits := chartFits(cells)
	cp.worthHead(c, y, y+partsApart, fits)
	scale := cp.worthScale(fits)
	for _, col := range columns {
		y += partsApart
		by, against := scale.of(col)
		c.line(turnedNameAt, y, turnedName(col, l.names))
		worthChart(c, cp.f.Look, l.at, y, cells, worthChartRows, compareLay, by, against)
		y += worthChartRows + 1
		c.line(l.at, y, fitParts(cells, peakForms(by, col.all).fitting(cells)...))
	}
	return y
}
