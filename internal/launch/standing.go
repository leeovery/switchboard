package launch

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

// The client waits longer than this on a busy router, which would hold the
// launch up.
const documentWait = time.Second

// r.Document must not be nil.
func (r Route) document(ctx context.Context, pool string) (status.Document, error) {
	asking, cancel := context.WithTimeout(ctx, documentWait)
	defer cancel()
	return r.Document(asking, pool)
}

// The zero standing has nothing against any account.
type standing struct {
	doc  status.Document
	read bool
	kept func(id string, token tokens.Token) router.KeptHold
}

func (s standing) against(id string, token tokens.Token) string {
	switch {
	case s.read:
		i := slices.IndexFunc(s.doc.Accounts, func(a status.Account) bool { return strings.EqualFold(a.ID, id) })
		if i < 0 {
			return "the router doesn't route it yet"
		}
		return barredBy(s.doc.Accounts[i], s.doc.GeneratedAt)
	case s.kept != nil:
		return keptBack(s.kept(id, token))
	}
	return ""
}

func barredBy(a status.Account, now time.Time) string {
	switch a.Barred(now) {
	case status.BarForeign:
		return "its token is another subscription's"
	case status.BarTokenless:
		return "the router has no usable token for it"
	case status.BarTokenRefused:
		return "the upstream refused its token"
	case status.BarReadRefused:
		return "its last read was refused (" + string(a.RefusedRead) + ")"
	}
	return ""
}

func keptBack(hold router.KeptHold) string {
	switch {
	case hold.Foreign:
		return "the router kept its token as another subscription's"
	case hold.RefusedRead != "":
		return "the router kept its last read refused (" + string(hold.RefusedRead) + ")"
	}
	return ""
}

func (r Route) standing(ctx context.Context, state routerState, in place) standing {
	if !state.routable() {
		return standing{kept: r.Held}
	}
	if r.Document == nil {
		return standing{}
	}
	doc, err := r.document(ctx, in.id())
	if err != nil {
		logger.Info("can't ask the router how the pool's accounts stand", "router", state.name, "pool", in.id(), "error", err)
		return standing{}
	}
	return standing{doc: doc, read: true}
}
