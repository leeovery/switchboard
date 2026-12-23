package dashboard

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/setup"
)

type SetupPasteCard struct {
	Name     string
	Token    Field
	Checking bool
	Why      string
}

const (
	pasteAsks   = "Paste the token you made with claude setup-token"
	pasteSays   = "Setup checks it with the API, then saves it, a year from today."
	pasteName   = "Token"
	pasteHint   = "shown as dots"
	pasteJoined = "A token copied across lines is joined up, the card's edges left out."
)

var pasteKeys = []Key{{Key: "enter", Does: "save"}, cancelKey}

func (p SetupPasteCard) card(width int, now time.Time) *setupCard {
	content := width - 2*cardInset
	b := tokenBody{width: content}
	if p.Checking {
		b.underWay(now, setup.MakingChecks)
	} else {
		b.says(line{{pasteAsks, titleInk}})
	}
	b.says(line{{pasteSays, secondaryInk}}).gap()
	k := &setupCard{card: Card{title: "PASTE A TOKEN · " + strings.ToUpper(p.Name), width: width, body: b.lines}}
	token := p.Token
	token.Typing, token.Hidden = !p.Checking, true
	k.text(textField{name: pasteName, hint: pasteHint, wrong: p.Why, field: token}, tokenSaysAt, content)
	b.lines = k.card.body
	k.card.body = b.gap().says(line{{pasteJoined, mutedInk}}).lines
	if !p.Checking {
		k.card.keys = pasteKeys
	}
	return k
}
