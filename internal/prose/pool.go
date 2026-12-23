package prose

import "strings"

const (
	NoAccounts = "no accounts"
	NoneRouted = "no accounts routed yet"
)

// EmptyPool returns paragraphs of one sentence a line. No dirs means the unfenced pool, and
// waiting counts the accounts the config gives it that the router hasn't taken up.
func EmptyPool(label, id string, dirs []string, waiting int) [][]string {
	where, held := "outside every fence", "It holds every directory outside a fence"
	if len(dirs) > 0 {
		cleaned := make([]string, len(dirs))
		for i, d := range dirs {
			cleaned[i] = Clean(d)
		}
		where, held = "in "+ListOr(cleaned), "Its directories stay fenced"
	}
	label, id = LabelOr(label, id), Clean(id)
	none, how := " has no accounts", []string{
		"Add one with switchboard accounts add <label> --pool " + id + ", or in switchboard setup.",
		"Move one in with switchboard accounts edit <id> --pool " + id + ".",
	}
	if waiting > 0 {
		none, how = " has no accounts the router routes yet", []string{
			"The config gives it " + Counted(waiting, "account") + ", which the router takes up as it restarts, at a quiet moment.",
			"Restart it now with switchboard service restart.",
		}
	}
	return [][]string{
		{Clean(label) + none + ", so a session started " + where + " doesn't start."},
		how,
		{held + " until the pool is removed with switchboard pool remove " + id + "."},
	}
}

const OnePool = "there's one pool: add another with switchboard pool add"

func TurnFailed(why string) string {
	// A config that can't be read gives several lines, and a key line holds one.
	first, _, _ := strings.Cut(why, "\n")
	return "can't turn to the next pool: " + Clean(first)
}

// PoolLed is "Acme · title", or title alone if pool is "".
func PoolLed(pool, title string) string {
	if pool == "" {
		return title
	}
	return Clean(pool) + " · " + title
}
