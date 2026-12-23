package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const namingASession = `Name a session by its id, or as much of it as is unique among the sessions
routed in the last hour: switchboard status lists them, Claude Code's /status
shows a session's own, and inside one, $CLAUDE_CODE_SESSION_ID holds its id.`

// With a pool named, a session the router hasn't seen there fails here, so
// nothing is asked of another pool's.
func (a *app) findSession(ctx context.Context, client *router.Client, names status.Names, given, pool string) (string, error) {
	id, answered, err := a.lookUpSession(ctx, client, names, given, pool)
	if err != nil || answered != nil || pool == "" {
		return id, err
	}
	_, err = client.InPool(pool).Session(ctx, id)
	return id, err
}

// The session is returned only if the router answers for given as a whole id.
// An id that starts none listed comes back as it is: it may be the whole id of
// a session idle for over an hour.
func (a *app) lookUpSession(ctx context.Context, client *router.Client, names status.Names, given, pool string) (string, *status.Session, error) {
	client = client.InPool(pool)
	s, err := client.Session(ctx, given)
	switch {
	case err == nil:
		return given, &s, nil
	case !errors.Is(err, router.ErrUnknownSession):
		return "", nil, err
	}
	list := client.SessionsInEveryPool
	if pool != "" {
		list = client.Sessions
	}
	sessions, err := list(ctx)
	if err != nil {
		return "", nil, err
	}
	named := views.NamedRouted(given, sessions, a.Now(), names)
	if named.Several != nil {
		return "", nil, several(given, named.Several)
	}
	return named.ID, nil, nil
}

func several(given string, lines []string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "session %s could be any of these, so give more of its id:", redact.Text(prose.Clean(given)))
	for _, line := range lines {
		fmt.Fprintf(&b, "\n  %s", line)
	}
	return errors.New(b.String())
}
