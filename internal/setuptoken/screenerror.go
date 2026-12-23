package setuptoken

import "fmt"

// ScreenError is setup-token giving no token Make could read. Its message never
// holds what setup-token drew, which can hold the token.
type ScreenError struct {
	reason string
	// A pointer, so that no way fmt prints the error prints the token it can hold.
	screen *string
	cause  error
}

func newScreenError(reason, screen string, cause error) *ScreenError {
	return &ScreenError{reason: reason, screen: &screen, cause: cause}
}

func exitedWithout(screen string, exit error) *ScreenError {
	return newScreenError("setup-token exited without making a token", screen, exit)
}

// setup-token's own words stay on the screen, as they could hold what no error
// should say.
func failedAt(screen string) *ScreenError {
	return newScreenError("setup-token showed an error", screen, nil)
}

func notHandedOver(screen string) *ScreenError {
	return newScreenError("setup-token didn't hand switchboard its sign-in address", screen, nil)
}

func notAnAddress(screen string) *ScreenError {
	return newScreenError("setup-token handed switchboard something other than an https sign-in address", screen, nil)
}

func unreadable(screen string, cause error) *ScreenError {
	return newScreenError("setup-token said it made a token, but its screen didn't show one", screen, cause)
}

func (e *ScreenError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s (%v)", e.reason, e.cause)
	}
	return e.reason
}

func (e *ScreenError) Unwrap() error {
	return e.cause
}

// Screen can hold a token: show it to the person, never log it.
func (e *ScreenError) Screen() string {
	if e.screen == nil {
		return ""
	}
	return *e.screen
}
