package claudetest

import (
	"net/http"

	"github.com/leeovery/switchboard/internal/quota"
)

// The API's message is cut to the 60 characters a probe's error keeps.
var (
	ErrSubscriptionEnded = ReadRefused(http.StatusForbidden, "HTTP 403 · OAuth authentication is currently not allowed for this organ", quota.SubscriptionEnded)
	ErrTokenRefused      = ReadRefused(http.StatusUnauthorized, "HTTP 401 · Invalid bearer token", quota.TokenRefused)
)

func ReadRefused(status int, text string, refused quota.ReadRefusal) error {
	return readRefused{status: status, text: text, refused: refused}
}

type readRefused struct {
	status  int
	text    string
	refused quota.ReadRefusal
}

func (e readRefused) Error() string {
	return e.text
}

func (e readRefused) RefusedRead() quota.ReadRefusal {
	return e.refused
}

func (e readRefused) APIStatus() int {
	return e.status
}
