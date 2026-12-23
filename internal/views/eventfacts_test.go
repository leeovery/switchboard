package views_test

import (
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

func TestEachEventsFactsAreWorkedOutOverTheRunOfEventsAtEachHardMoment(t *testing.T) {
	for _, hm := range viewstest.EventMoments() {
		t.Run(hm.Name, func(t *testing.T) {
			events := make([]status.Event, len(hm.Events))
			for i, line := range hm.Events {
				events[i] = line.Event
			}
			for i, got := range views.TakeFacts(status.NameOfKey, events) {
				line := hm.Events[i]
				if want := hm.Facts[viewstest.KeyOf(line)]; !sameFacts(got, want) {
					t.Errorf("the %s event %d has facts %+v, want %+v", line.Kind, line.ID, got, want)
				}
			}
		})
	}
}

func sameFacts(got views.TakenFacts, want viewstest.Facts) bool {
	return got.RunsOut.Equal(want.RunsOut) && got.Moved == want.Moved && got.To == want.To && slices.Equal(got.Windows, want.Windows)
}
