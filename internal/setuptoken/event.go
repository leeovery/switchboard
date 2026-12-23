package setuptoken

import (
	"log/slog"
	"net/url"

	"github.com/leeovery/switchboard/internal/redact"
)

type Step int

// The zero Step is none.
const (
	StepAddress Step = iota + 1
	StepWaiting
	StepMade
)

type Opened int

type Opening struct {
	Opened Opened
	// "" unless Opened is OpenedPrivately.
	Browser string
}

const (
	// The caller shows it, to be opened on this machine, as the sign-in page returns
	// to it.
	NotOpened Opened = iota
	OpenedInBrowser
	OpenedPrivately
)

type Event struct {
	Step    Step
	Address Address
	// Unopened is why the Opener couldn't open it, where Opened is NotOpened.
	Opening
	Unopened error
}

// An Address proves the sign-in is the one setup-token started, so it's never
// logged.
type Address struct {
	// A pointer, so that no way fmt prints an Address prints it.
	url *string
}

// ParseAddress takes https alone: open would open anything else as a file or an
// application.
func ParseAddress(raw string) (Address, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return Address{}, false
	}
	return Address{url: &raw}, true
}

func (a Address) Reveal() string {
	if a.url == nil {
		return ""
	}
	return *a.url
}

func (a Address) String() string {
	return redact.Placeholder
}

func (a Address) LogValue() slog.Value {
	return slog.StringValue(a.String())
}
