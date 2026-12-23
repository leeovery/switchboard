package router

import (
	"context"
	"net/http"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
)

const NotificationQueue = queueSize

func LedgerLines(t testing.TB, dir string) []ledger.Line {
	return ledgerLines(t, dir)
}

var DefaultHold = defaultHold

type Zeros = zeros

func (r *Router) SetChooser(c Chooser) {
	r.proxy.chooser = c
}

func (c *Client) HTTP() *http.Client {
	return c.http
}

func (r *Router) InFlightOf(session, model string) []string {
	r.stream.mu.Lock()
	defer r.stream.mu.Unlock()
	var ids []string
	for id, f := range r.stream.flying {
		if f.of == (key{session: session, model: model}) {
			ids = append(ids, id)
		}
	}
	return ids
}

func RunRouter(ctx context.Context, r *Router) error {
	return r.run(ctx)
}

// The round the writer makes as it starts can come after the router answers, so
// this waits until that's done.
func (r *Router) TendHistory(ctx context.Context) error {
	return r.history.tendNow(ctx)
}
