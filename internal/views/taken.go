package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// read keeps the raw lines for the open session's page, which decodes them only if the store holds
// it.
type Taken struct {
	gained takenLines
	days   map[string]takenLines
	read   tailRead
}

type tailRead struct {
	gained []ledger.Held
	days   map[string][]ledger.Held
}

// Each session's requests are in inOrder's order, each once and unpriced.
type takenLines map[string][]heldRequest

// Took decodes a read off the event loop.
func Took(gained []ledger.Held, days map[string][]ledger.Held) Taken {
	return PoolRead{}.Took(gained, days)
}

func takenOf(lines []ledger.Held) takenLines {
	taken := make(takenLines)
	for i := range lines {
		if l := &lines[i].Line; isRequest(l) {
			taken[l.Session] = append(taken[l.Session], heldRequestOf(l))
		}
	}
	for id, requests := range taken {
		taken[id] = distinct(requests)
	}
	return taken
}

// Of a request given twice the first is kept, whatever the second says: the store, given the second
// in a later read, reads the session whole to keep it too (gained). Requests without ids are all
// kept.
func distinct(requests []heldRequest) []heldRequest {
	read := countedOnceOf(len(requests))
	kept := slices.DeleteFunc(requests, func(r heldRequest) bool {
		k, _ := r.idKey()
		return read.again(k, 0)
	})
	slices.SortStableFunc(kept, inOrder)
	return kept
}
