package status

import "github.com/leeovery/switchboard/internal/quota"

// Extra usage serves an account's requests past its limit, and bills for them.
type ExtraState int

const (
	ExtraNotRead ExtraState = iota
	ExtraOff
	ExtraOn
)

func (a AccountNow) ExtraSaid() ExtraState {
	switch {
	case !a.Extra.Given():
		return ExtraNotRead
	case a.Extra.Status == quota.StatusRejected:
		return ExtraOff
	}
	return ExtraOn
}

type AllExtra struct {
	// ExtraOff claims every account is off, so one not read makes it
	// ExtraNotRead.
	State  ExtraState
	On, Of int
}

func ExtraOfAll(accounts []AccountNow) AllExtra {
	all := AllExtra{Of: len(accounts)}
	off := 0
	for _, a := range accounts {
		switch a.ExtraSaid() {
		case ExtraOn:
			all.On++
		case ExtraOff:
			off++
		}
	}
	switch {
	case all.On > 0:
		all.State = ExtraOn
	case off > 0 && off == all.Of:
		all.State = ExtraOff
	}
	return all
}

func (m Moment) ExtraOf(ids []string) AllExtra {
	accounts := make([]AccountNow, len(ids))
	for i, id := range ids {
		accounts[i], _ = m.Account(id)
	}
	return ExtraOfAll(accounts)
}
