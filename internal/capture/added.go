package capture

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

const addedID = "spare"

// added is the auto world with spare added today at 09:44, so its Runway lane
// is new in its view.
func (a accountWorlds) added() accountWorld {
	return a.addedUsing("added", .12)
}

// pastTheView has spare's week at 6% by 14:40, on pace to run out early on
// Thursday 8 October, before its 09:44 reset and past the live view, which ends
// on Wednesday 7th at 14:40.
func (a accountWorlds) pastTheView() accountWorld {
	return a.addedUsing("pastTheView", .06)
}

func (a accountWorlds) addedUsing(name string, used float64) accountWorld {
	return a.kept(name, func() accountWorld {
		t := a.today().three(true)
		since := t.at(9, 44, 0)
		t.session(addedID, since, false, level{t.at(14, 41, 0), .46})
		week := window{account: addedID, key: accountKey, resets: since.Add(7 * quota.Day)}
		t.read.at(week, since, 0)
		t.read.rise(week, since, t.at(14, 40, 0), 0, used, .01)
		w := a.autoOf(t)
		i := slices.IndexFunc(tenAccounts, func(c config.Account) bool { return c.ID == addedID })
		w.accounts = append(w.accounts, tenAccounts[i])
		w.history = slices.DeleteFunc(t.history(w.accounts), func(r readings.Reading) bool { return r.Account == addedID && r.At.Before(since.UTC()) })
		return w
	})
}
