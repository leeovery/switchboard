package dashboard

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/theme"
)

type SetupEditCard struct {
	Name           string
	Label, Reserve Field
	Plans          []string
	Plan           string
	Pool           *SetupPool
	Primary        bool
	// PrimaryHint and ReserveHint are of the pool chosen, read only if Pool is set.
	PrimaryHint string
	ReserveHint string
	Chosen      setup.Field
	Refused     setup.Field
	Why         string
}

type SetupPool struct {
	Options []string
	Chosen  int
	Hint    string
	Warning string
	// While New is set, enter opens the new pool card, whichever field is chosen.
	New bool
}

type SetupNewPoolCard struct {
	Label Field
	Dirs  []Field
	// Chosen is 0 for the label, 1 to len(Dirs) for a directory, and past that for
	// another.
	Chosen  int
	Refused setup.Field
	// Dir is which of Dirs is refused, if Refused is the directories.
	Dir int
	Why string
}

type SetupReserveCard struct {
	Name    string
	Reserve Field
	Why     string
}

type SetupAddCard struct {
	Label Field
	Plans []string
	// Plan is "" for none.
	Plan    string
	Pool    *SetupPool
	Chosen  setup.Field
	Refused setup.Field
	Why     string
}

type SetupWhichCard struct {
	Label  string
	Ask    setup.WhichAsk
	Chosen int
}

type SetupRemoveCard struct {
	Name, Refused string
}

// Its edges included.
const setupCardWidth = 80

const (
	labelName   = "Label"
	labelHint   = "what every screen calls it"
	planName    = "Plan"
	planHint    = "used to value usage"
	primaryName = "Primary"
	primaryHint = "the account the Claude apps are signed in to"
	reserveName = "Reserve"
	reserveHint = setup.AppsReserveHint
	poolName    = "Pool"
	dirName     = "Directory"
	dirHint     = "a session started here, or in any folder inside, is in the pool"
	anotherDir  = "another directory"
)

var newPoolSays = []line{
	{{"A pool's accounts serve only the sessions started in its directories,", mutedInk}},
	{{"and those sessions go out on its accounts alone.", mutedInk}},
}

const addCardIntro = "Each account is one Claude subscription: a Pro, Max or Ultra plan."

var addTokenSays = []line{
	{{"Setup then creates a token with claude setup-token. You approve it in", secondaryInk}},
	{{"the browser while signed in to this subscription. Tokens last a year.", secondaryInk}},
}

var (
	primaryChoices = []string{"no", "yes"}
	editKeys       = []Key{{Key: "tab", Does: "next"}, {Key: "←→", Does: "select"}, {Key: "enter", Does: "save"}, {Key: "esc", Does: "cancel"}}
	addKeys        = []Key{{Key: "tab", Does: "next"}, {Key: "enter", Does: "create token"}, {Key: "esc", Does: "cancel"}}
	newPoolKeys    = []Key{{Key: "tab", Does: "next"}, {Key: "enter", Does: "create pool"}, {Key: "esc", Does: "back"}}
	makingPoolKey  = Key{Key: "enter", Does: "new pool"}
	addingDirKey   = Key{Key: "enter", Does: "add a directory"}
	whichKeys      = []Key{{Key: "↑↓", Does: "select"}, {Key: "enter", Does: "save"}, {Key: "esc", Does: "cancel"}}
	removeKeys     = []Key{{Key: "enter", Does: "remove"}, {Key: "esc", Does: "keep it"}}
	reserveKeys    = []Key{{Key: "enter", Does: "save"}, {Key: "esc", Does: "no reserve"}}
)

const (
	removeSays  = " is taken out of the config, and its token file deleted, so no requests are routed to it."
	removeKeeps = "Its Claude subscription is left as it is."
)

type setupCard struct {
	card   Card
	fields []cardField
}

type cardField struct {
	row, at int
	field   textField
}

func (s Setup) card(width int) *setupCard {
	switch s.At {
	case SetupAccounts:
		return s.accountsCard(width)
	case SetupLink:
		return s.offerCard(width)
	}
	return nil
}

func (s Setup) accountsCard(width int) *setupCard {
	if s.Accounts == nil {
		return nil
	}
	cardWidth, _ := cardAcross(width, setupCardWidth)
	switch a := s.Accounts; {
	case a.NewPool != nil:
		return a.NewPool.card(cardWidth)
	case a.Add != nil:
		return a.Add.card(cardWidth)
	case a.Edit != nil:
		return a.Edit.card(cardWidth)
	case a.Remove != nil:
		return a.Remove.card(cardWidth)
	case a.Token != nil:
		return a.Token.card(cardWidth, s.Now)
	case a.Paste != nil:
		return a.Paste.card(cardWidth, s.Now)
	case a.Which != nil:
		return a.Which.card(cardWidth)
	case a.Reserve != nil:
		return a.Reserve.card(cardWidth)
	}
	return nil
}

func (s Setup) cardSpins() bool {
	switch {
	case s.At == SetupLink:
		return s.Linking.Offer != nil && s.Linking.Offer.Adding
	case s.At != SetupAccounts || s.Accounts == nil:
		return false
	}
	switch a := s.Accounts; {
	case a.Token != nil:
		return a.Token.Stage.spins()
	case a.Paste != nil:
		return a.Paste.Checking
	}
	return false
}

func (s Setup) tokenCard() *SetupTokenCard {
	if s.At != SetupAccounts || s.Accounts == nil {
		return nil
	}
	return s.Accounts.Token
}

func (k setupCard) draw(c *canvas) {
	k.card.draw(c)
	x, y, _, _ := k.card.box(c.width, c.height())
	shown := len(k.card.shown(c.height()))
	for _, f := range k.fields {
		if f.row < shown {
			// Card.draw puts its body's first row two under the card's top.
			f.field.draw(c, x+cardInset+f.at, y+2+f.row, k.card.width-2*cardInset-f.at)
		}
	}
}

func (e SetupEditCard) card(width int) *setupCard {
	content := width - 2*cardInset
	focus := cardFocus{chosen: e.Chosen, refused: e.Refused, why: e.Why}
	k := &setupCard{card: Card{title: "EDIT " + strings.ToUpper(e.Name), width: width, keys: poolKeys(editKeys, e.Pool)}}
	k.text(focus.textField(setup.LabelField, labelName, "", e.Label), 0, content)
	primary := 0
	if e.Primary {
		primary = 1
	}
	k.card.body = append(k.card.body, nil, focus.planRow(content, e.Plans, e.Plan), hintUnder(content, planHint), nil)
	k.card.body = append(k.card.body, focus.poolRows(content, e.Pool)...)
	primaryHinted, reserveHinted := e.hints()
	k.card.body = append(k.card.body,
		optionsRow(content, primaryName, primaryChoices, primary, e.Chosen == setup.PrimaryField),
		hintUnder(content, primaryHinted),
		nil,
	)
	k.text(focus.textField(setup.ReserveField, reserveName, reserveHinted, e.Reserve), 0, content)
	return k
}

func (e SetupEditCard) hints() (primary, reserve string) {
	if e.Pool != nil {
		return e.PrimaryHint, e.ReserveHint
	}
	return primaryHint, reserveHint
}

func (f cardFocus) poolRows(width int, pool *SetupPool) []line {
	if pool == nil {
		return nil
	}
	rows := []line{optionsRow(width, poolName, pool.Options, pool.Chosen, f.chosen == setup.PoolField), hintUnder(width, pool.Hint)}
	rows = append(rows, saidUnder(width, pool.Warning, warningInk)...)
	return append(append(rows, f.whyUnder(setup.PoolField, width)...), nil)
}

func (f cardFocus) whyUnder(of setup.Field, width int) []line {
	if f.refused != of {
		return nil
	}
	return saidUnder(width, f.why, errorInk)
}

func saidUnder(width int, said string, in ink) []line {
	if said == "" {
		return nil
	}
	var rows []line
	for _, l := range (line{{said, in}}).wrap(width - valueAt(width)) {
		rows = append(rows, append(line{spaces(valueAt(width))}, l...))
	}
	return rows
}

func poolKeys(keys []Key, pool *SetupPool) []Key {
	if pool == nil || !pool.New {
		return keys
	}
	keys = slices.Clone(keys)
	keys[slices.IndexFunc(keys, func(k Key) bool { return k.Key == makingPoolKey.Key })] = makingPoolKey
	return keys
}

func (r SetupReserveCard) card(width int) *setupCard {
	content := width - 2*cardInset
	asked := setup.AskingReserve(r.Name)
	k := &setupCard{card: Card{title: "RESERVE · " + strings.ToUpper(r.Name), width: width, keys: reserveKeys}}
	for _, says := range asked.Says {
		k.card.body = append(k.card.body, line{{says, secondaryInk}}.wrap(content)...)
	}
	k.card.body = append(k.card.body, nil)
	k.text(textField{name: reserveName, hint: reserveHint, wrong: r.Why, field: r.Reserve}, 0, content)
	k.card.body = append(k.card.body, hintUnder(content, asked.Takes), nil)
	k.card.body = append(k.card.body, line{{asked.Elsewhere, mutedInk}}.wrap(content)...)
	return k
}

func (a SetupAddCard) card(width int) *setupCard {
	content := width - 2*cardInset
	focus := cardFocus{chosen: a.Chosen, refused: a.Refused, why: a.Why}
	k := &setupCard{card: Card{title: "ADD AN ACCOUNT", width: width, keys: poolKeys(addKeys, a.Pool)}}
	k.card.body = append(line{{addCardIntro, mutedInk}}.wrap(content), nil)
	k.text(focus.textField(setup.LabelField, labelName, labelHint, a.Label), 0, content)
	k.card.body = append(k.card.body, nil, focus.planRow(content, a.Plans, a.Plan))
	k.card.body = append(append(k.card.body, focus.whyUnder(setup.PlanField, content)...), nil)
	k.card.body = append(k.card.body, focus.poolRows(content, a.Pool)...)
	for _, l := range addTokenSays {
		k.card.body = append(k.card.body, l.wrap(content)...)
	}
	return k
}

func (w SetupWhichCard) card(width int) *setupCard {
	content := width - 2*cardInset
	k := &setupCard{card: Card{title: "WHICH ACCOUNT · " + strings.ToUpper(w.Label), width: width, keys: whichKeys}}
	for _, says := range w.Ask.Says {
		k.card.body = append(k.card.body, line{{says, secondaryInk}}.wrap(content)...)
	}
	k.card.body = append(append(k.card.body, nil), choiceRows(content, w.Ask.Choices, w.Chosen)...)
	return k
}

func choiceRows(width int, choices []setup.WhichChoice, chosen int) []line {
	const markWidth = 2
	labels, seen := 0, 0
	for _, c := range choices {
		labels = max(labels, line{{c.Label, mutedInk}}.width())
		seen = max(seen, line{{c.Seen, faintInk}}.width())
	}
	labels = min(labels, width-markWidth-choicesApart-seen)
	rows := make([]line, len(choices))
	for i, c := range choices {
		mark, k := "□ ", mutedInk
		if i == chosen {
			mark, k = "■ ", ink{token: theme.TextPrimary, bold: true}
		}
		label := line{{c.Label, k}}.fit(labels)
		row := append(line{{mark, choiceMarkInk}}, label...)
		if c.Seen != "" {
			row = append(row, spaces(labels-label.width()+choicesApart), span{c.Seen, faintInk})
		}
		rows[i] = row
	}
	return rows
}

type cardFocus struct {
	chosen, refused setup.Field
	why             string
}

func (f cardFocus) textField(of setup.Field, name, hint string, value Field) textField {
	field := textField{name: name, hint: hint, field: value}
	field.field.Typing = f.chosen == of
	if f.refused == of {
		field.wrong = f.why
	}
	return field
}

func (f cardFocus) planRow(width int, plans []string, plan string) line {
	return optionsRow(width, planName, planNames(plans), slices.Index(plans, plan), f.chosen == setup.PlanField)
}

func (n SetupNewPoolCard) card(width int) *setupCard {
	content := width - 2*cardInset
	focus := cardFocus{chosen: setup.NoField, refused: n.Refused, why: n.Why}
	if n.Chosen == 0 {
		focus.chosen = setup.PoolLabelField
	}
	keys := newPoolKeys
	if n.Chosen > len(n.Dirs) {
		keys = slices.Clone(keys)
		keys[1] = addingDirKey
	}
	k := &setupCard{card: Card{title: "NEW POOL", width: width, keys: keys}}
	for _, l := range newPoolSays {
		k.card.body = append(k.card.body, l.wrap(content)...)
	}
	k.card.body = append(k.card.body, nil)
	k.text(focus.textField(setup.PoolLabelField, labelName, labelHint, n.Label), 0, content)
	k.card.body = append(k.card.body, nil)
	for i, dir := range n.Dirs {
		f := textField{field: dir}
		f.field.Typing = n.Chosen == i+1
		if i == 0 {
			f.name = dirName
		}
		if n.Refused == setup.DirsField && n.Dir == i {
			f.wrong = n.Why
		}
		k.text(f, 0, content)
		if i == 0 {
			k.card.body = append(k.card.body, hintUnder(content, dirHint))
		}
	}
	k.card.body = append(k.card.body, anotherDirRow(content, n.Chosen > len(n.Dirs)))
	return k
}

func anotherDirRow(width int, chosen bool) line {
	if !chosen {
		return line{spaces(valueAt(width)), {"+ " + anotherDir, faintInk}}
	}
	return line{spaces(valueAt(width)), {"+", ink{token: theme.AccentKey, bold: true}}, {" " + anotherDir, ink{token: theme.TextPrimary}}}
}

func (k *setupCard) text(f textField, at, content int) {
	k.fields = append(k.fields, cardField{row: len(k.card.body), at: at, field: f})
	k.card.body = append(k.card.body, make([]line, 1+len(f.wrongLines(content-at)))...)
}

func (r SetupRemoveCard) card(width int) *setupCard {
	k := &setupCard{card: Card{title: "REMOVE " + strings.ToUpper(r.Name), width: width, keys: removeKeys}}
	content := width - 2*cardInset
	says := line{{r.Name, titleInk}, {removeSays, secondaryInk}}
	k.card.body = append(says.wrap(content), line{{removeKeeps, mutedInk}})
	if r.Refused != "" {
		k.card.body = append(append(k.card.body, nil), line{{r.Refused, errorInk}}.wrap(content)...)
	}
	return k
}

var choiceMarkInk = ink{token: theme.AccentKey}

func optionsRow(width int, name string, options []string, chosen int, active bool) line {
	l := line{{name, dimInk}}.fit(fieldParts(width)[fieldName].Size)
	l = append(l, spaces(valueAt(width)-l.width()))
	for i, option := range options {
		if i > 0 {
			l = append(l, spaces(choicesApart))
		}
		mark, k := "□ ", mutedInk
		if i == chosen {
			mark, k = "■ ", ink{token: theme.TextPrimary, bold: active}
		}
		l = append(l, span{mark, choiceMarkInk}, span{option, k})
	}
	return l
}

const choicesApart = 4

func hintUnder(width int, hint string) line {
	return line{spaces(valueAt(width)), {hint, faintInk}}
}

func planNames(plans []string) []string {
	names := make([]string, len(plans))
	for i, p := range plans {
		names[i] = setup.PlanName(p)
		if names[i] == "" {
			names[i] = notSet
		}
	}
	return names
}
