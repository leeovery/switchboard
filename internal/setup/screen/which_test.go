package screen

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/setup"
)

func teamAsked() *setup.Asked {
	return &setup.Asked{Question: accounts.Question{Named: true, Choices: []identity.Entry{
		{ID: "spare", Label: "Spare", Removed: time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)},
		{ID: "old", Label: "Old", Removed: time.Date(2026, 3, 2, 23, 30, 0, 0, time.UTC)},
	}}}
}

const madeTeam = "test-token-team"

func askingTeam(t *testing.T, asked *setup.Asked) *harness {
	t.Helper()
	h := accountsHarness(t, frame3Steps())
	h.steps.answerFor = setup.TokenFor{Account: config.NewAccount{Label: "team"}, Add: true}
	h.start()
	addTeam(h, 3, setup.Tokened{Result: setup.TokenAsked, Asked: asked, Shown: []string{madeTeam}})
	return h
}

var whichCardOpened = []string{
	"",
	"  This subscription's organization matches no account this Mac has had.",
	"  Is it a new account, or one removed before switchboard made ids?",
	"",
	"  ■ new account",
	"  □ Spare          last seen 14 Sep 2026",
	"  □ Old            last seen 3 Mar 2026",
	"",
	"                                         ↑↓ select   enter save   esc cancel",
}

func TestATokenAskedAboutOpensTheCardAskingWhich(t *testing.T) {
	h := askingTeam(t, teamAsked())
	if h.model.token != nil {
		t.Errorf("asked about, the token card is %+v, want it given way to the card asking which", h.model.token)
	}
	checkCard(t, h, "WHICH ACCOUNT · TEAM", whichCardOpened)
	if review := h.model.status.review; review == nil || len(review.Accounts) != 3 {
		t.Errorf("asked about, the review is %+v, want nothing added", review)
	}
}

func TestTheCardAskingWhichMovesItsChoice(t *testing.T) {
	h := askingTeam(t, teamAsked())
	for _, tt := range []struct {
		key  string
		want int
	}{{"down", 1}, {"j", 2}, {"down", 2}, {"up", 1}, {"k", 0}, {"k", 0}} {
		h.pressAndDeliver(tt.key)
		if got := h.model.which.chosen; got != tt.want {
			t.Fatalf("%s chose answer %d, want %d", tt.key, got, tt.want)
		}
	}
	h.pressAndDeliver("down")
	if got := h.cardRow("■"); !strings.HasPrefix(got, "  ■ Spare") {
		t.Errorf("the row marked reads %q, want Spare's", got)
	}
}

func TestEnterSavesTheTokenAsTheAnswerChosenSays(t *testing.T) {
	tests := []struct {
		name  string
		downs int
		want  accounts.Answer
	}{
		{name: "a new account", downs: 0, want: accounts.Answer{New: true}},
		{name: "one it may be", downs: 2, want: accounts.Answer{ID: "old"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked := teamAsked()
			h := askingTeam(t, asked)
			for range tt.downs {
				h.pressAndDeliver("down")
			}
			answered := h.press("enter")
			if !h.model.which.saving {
				t.Fatal("enter, and the card isn't saving")
			}
			for _, k := range []string{"up", "down", "esc", "enter"} {
				h.deliver(h.press(k)...)
			}
			if card := h.model.which; card == nil || card.chosen != tt.downs {
				t.Fatalf("while it's saving, the card is %+v, want it open as it was", card)
			}
			h.deliver(answered...)
			if want := []fakeAnswer{{asked: asked, answer: tt.want}}; !slices.Equal(h.steps.answers, want) {
				t.Errorf("Answer was given %+v, want %+v", h.steps.answers, want)
			}
			if h.model.which != nil {
				t.Errorf("saved, the card is %+v, want it closed", h.model.which)
			}
			if review := h.model.status.review; review == nil || len(review.Accounts) != 4 || h.model.chosen != 3 {
				t.Errorf("saved, the review is %+v, row %d chosen; want team added, its row chosen", review, h.model.chosen)
			}
		})
	}
}

func TestAnAnswerThatSavesNothing(t *testing.T) {
	again := &setup.Asked{Question: accounts.Question{Named: true, Choices: []identity.Entry{{ID: "old", Label: "Old"}}}}
	tests := []struct {
		name  string
		ends  setup.Tokened
		card  string
		check func(t *testing.T, h *harness)
	}{
		{name: "asked again", ends: setup.Tokened{Result: setup.TokenAsked, Asked: again}, card: "WHICH ACCOUNT · TEAM", check: func(t *testing.T, h *harness) {
			if card := h.model.which; card.asked != again || card.chosen != 0 {
				t.Errorf("asked again, the card is %+v, want it asking afresh, a new account chosen", card)
			}
		}},
		{name: "configured already", ends: setup.Tokened{Result: setup.TokenSameAccount, SameAs: "Side"}, card: "NEW TOKEN · TEAM", check: func(t *testing.T, h *harness) {
			if h.model.token == nil || h.model.token.unsaved == nil {
				t.Errorf("refused, the token card is %+v, want it saying why", h.model.token)
			}
		}},
		{name: "cancelled", ends: setup.Tokened{Result: setup.TokenCancelled}, card: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := askingTeam(t, teamAsked())
			h.steps.answerEnds = &tt.ends
			h.pressAndDeliver("down")
			h.pressAndDeliver("enter")
			if title, _ := h.card(); title != tt.card {
				t.Errorf("answered, the card open is %q, want %q", title, tt.card)
			}
			if tt.check != nil {
				tt.check(t, h)
			}
			if review := h.model.status.review; review == nil || len(review.Accounts) != 3 {
				t.Errorf("answered, the review is %+v, want nothing added", review)
			}
		})
	}
}

func TestEscClosesTheCardAskingWhich(t *testing.T) {
	t.Run("made", func(t *testing.T) {
		h := askingTeam(t, teamAsked())
		h.pressAndDeliver("esc")
		title, rows := h.card()
		if title != "NEW TOKEN · TEAM" || !slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, madeTeam) }) {
			t.Errorf("esc left the card %q reading\n%s\nwant team's token card, showing the token", title, strings.Join(rows, "\n"))
		}
		if unsaved, _ := h.model.tokenLeft(); len(unsaved) != 1 || !slices.Equal(unsaved[0].Tokened.Shown, []string{madeTeam}) {
			t.Errorf("tokenLeft() = %+v, want the token given back", unsaved)
		}
		checkNothingAnswered(t, h)
	})
	t.Run("pasted", func(t *testing.T) {
		h := pastingTeamAsked(t)
		h.pressAndDeliver("esc")
		if title, _ := h.card(); title != "" {
			t.Errorf("esc left the card %q open", title)
		}
		checkNothingAnswered(t, h)
	})
}

func checkNothingAnswered(t *testing.T, h *harness) {
	t.Helper()
	if len(h.steps.answers) != 0 {
		t.Errorf("Answer was given %+v, want nothing answered", h.steps.answers)
	}
	if review := h.model.status.review; review == nil || len(review.Accounts) != 3 {
		t.Errorf("the review is %+v, want nothing added", review)
	}
}

func TestAnAnswerSavedOnceTheScreenWentIsHowSetupsLeft(t *testing.T) {
	notSaved := setup.Tokened{Result: setup.TokenNotSaved, Why: "the config changed while it was being edited", Shown: []string{madeTeam}}
	tests := []struct {
		name string
		ends setup.Tokened
		want []setup.Tokened
	}{
		{name: "saved", ends: saved},
		{name: "not saved", ends: notSaved, want: []setup.Tokened{notSaved}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := askingTeam(t, teamAsked())
			h.steps.answerEnds = &tt.ends
			h.press("enter")
			if unsaved, _ := h.model.tokenLeft(); !reflect.DeepEqual(tokeneds(unsaved), tt.want) {
				t.Errorf("tokenLeft() = %+v, want %+v", unsaved, tt.want)
			}
		})
	}
}

func TestAPastedTokenAskedAboutOpensTheCardAskingWhich(t *testing.T) {
	h := pastingTeamAsked(t)
	if h.model.paste != nil {
		t.Errorf("asked about, the paste card is %+v, want it given way to the card asking which", h.model.paste)
	}
	checkCard(t, h, "WHICH ACCOUNT · TEAM", whichCardOpened)
}

func pastingTeamAsked(t *testing.T) *harness {
	t.Helper()
	h := accountsHarness(t, frame3Steps())
	h.steps.making = fakeMaking{steps: []setup.Making{privately, approving}, ends: &notMade}
	h.steps.pasteEnds = &setup.Tokened{Result: setup.TokenAsked, Asked: teamAsked()}
	h.start()
	for range 3 {
		h.pressAndDeliver("down")
	}
	h.pressAndDeliver("enter")
	h.typeIn("team")
	choosingUltra(h)
	h.pressAndDeliver("enter")
	h.hearAll(3)
	h.pressAndDeliver("p")
	h.typeIn(madeTeam)
	h.pressAndDeliver("enter")
	return h
}

func TestAMadeTokenAnAnswerDidntSaveIsGivenBack(t *testing.T) {
	notSaved := setup.Tokened{Result: setup.TokenNotSaved, Why: "the config changed while it was being edited", Shown: []string{madeTeam}}
	configuredSince := setup.Tokened{Result: setup.TokenNotSaved, Why: `the token is for "Side" (side), configured already, so nothing is saved`, Shown: []string{madeTeam}}
	tests := []struct {
		name string
		ends setup.Tokened
	}{
		{name: "not saved", ends: notSaved},
		{name: "configured already", ends: configuredSince},
	}
	for _, tt := range tests {
		for _, keys := range [][]string{nil, {"p", "esc"}} {
			t.Run(tt.name+" "+strings.Join(keys, " then "), func(t *testing.T) {
				h := askingTeam(t, teamAsked())
				h.steps.answerEnds = &tt.ends
				h.pressAndDeliver("enter")
				for _, key := range keys {
					h.pressAndDeliver(key)
				}
				if title, _ := h.card(); title != "NEW TOKEN · TEAM" {
					t.Errorf("the card open is %q, want team's token card", title)
				}
				if unsaved, _ := h.model.tokenLeft(); !reflect.DeepEqual(tokeneds(unsaved), []setup.Tokened{tt.ends}) {
					t.Errorf("tokenLeft() = %+v, want %+v, the token given back", unsaved, tt.ends)
				}
			})
		}
	}
}
