package status

import "github.com/leeovery/switchboard/internal/readings"

// ReadingsOf lets the documents the dashboard reads for itself, without the
// router, join the readings it judges by.
func (m Moment) ReadingsOf(id string) []readings.Reading {
	a, ok := m.doc.Account(id)
	if !ok || a.FetchedAt.IsZero() {
		return nil
	}
	return readings.Of(a.ID, a.Windows, a.FetchedAt, readings.FromProbe)
}
