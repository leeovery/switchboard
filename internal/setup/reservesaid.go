package setup

type ReserveAsk struct {
	Says      []string
	Takes     string
	Elsewhere string
}

func AskingReserve(name string) ReserveAsk {
	return ReserveAsk{
		Says: []string{
			name + " is the primary, the account the Claude apps are signed in to.",
			"Its reserve is the share of each of its windows kept back for them.",
		},
		Takes:     "a percentage, or " + reserveNone,
		Elsewhere: "Other accounts' reserves are set with e, or switchboard accounts edit.",
	}
}
