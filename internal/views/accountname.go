package views

import "github.com/leeovery/switchboard/internal/status"

func namedOf(n status.Namer, id string) status.AccountName {
	if id == "" {
		return status.AccountName{}
	}
	return n.Named(id)
}
