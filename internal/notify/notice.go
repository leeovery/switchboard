package notify

import "github.com/leeovery/switchboard/internal/prose"

// Notice is a notification due. Account is an id. News goes to the log, so it
// holds no label, as Message may.
type Notice struct {
	Account string
	News    string
	Message string
}

func RoomAgain(account, title string) Notice {
	return Notice{Account: account, News: "room again", Message: title + " has room again"}
}

// Warns reports whether warning, a share of a window's limit, is on: 0 is off.
func Warns(warning float64) bool {
	return warning > 0
}

func Passed(before, after, warning float64) bool {
	return Warns(warning) && before < warning && after >= warning
}

// Warning takes the window's name as status.NameOfWindow gives it, never
// Claude's "Session".
func Warning(account, title, window string, used float64) Notice {
	news := window + " at " + prose.Percent(used)
	return Notice{Account: account, News: news, Message: title + ": " + news}
}
