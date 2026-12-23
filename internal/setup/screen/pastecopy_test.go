package screen

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/setup"
)

// 108 characters, with hyphens where the card wraps it.
var madeWhole = "sk-ant-oat01-" + strings.Repeat("Ab3_x-Z9q", 11)[:93] + "AA"

type pastedThroughSetup struct {
	*fakeSteps
	setup *setup.Setup
}

func (s pastedThroughSetup) PasteToken(ctx context.Context, f setup.TokenFor, pasted string) (setup.Tokened, error) {
	return s.setup.PasteToken(ctx, f, pasted)
}

func cardOfMadeToken(t *testing.T, width, height int, ends setup.Tokened) (*harness, pastedThroughSetup) {
	t.Helper()
	fake := frame3Steps()
	fake.making = fakeMaking{steps: []setup.Making{privately, approving}, ends: &ends}
	real := newRegistered(t, threeAccounts).setup
	real.Accounts.Prober = func(string) accounts.Prober { return tokenAPI{} }
	steps := pastedThroughSetup{fakeSteps: fake, setup: real}
	h := accountsHarness(t, fake)
	cfg := h.config(dashboard.SetupAccounts)
	cfg.Steps = steps
	h.model = New(t.Context(), cfg)
	t.Cleanup(h.model.jobs.wait)
	h.update(tea.WindowSizeMsg{Width: width, Height: height})
	h.start()
	h.pressAndDeliver("down")
	h.pressAndDeliver("t")
	h.steps.nextMake(t)
	h.hearAll(3)
	return h, steps
}

func screenRows(h *harness, width int) [][]rune {
	var rows [][]rune
	for row := range strings.SplitSeq(ansi.Strip(h.model.View().Content), "\n") {
		r := []rune(row)
		rows = append(rows, append(r, []rune(strings.Repeat(" ", max(width-len(r), 0)))...))
	}
	return rows
}

func tokenRune(r rune) bool {
	return r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

type tokenAt struct {
	first, last, from, to int
	left, gutter, right   int
}

func locate(t *testing.T, rows [][]rune, token string) tokenAt {
	t.Helper()
	at := tokenAt{first: -1}
	for y, row := range rows {
		if i := strings.Index(string(row), "sk-ant-"); i >= 0 {
			at.first, at.from = y, len([]rune(string(row)[:i]))
			break
		}
	}
	if at.first < 0 {
		t.Fatal("no row shows the token's start")
	}
	seen := ""
	for y := at.first; y < len(rows) && seen != token; y++ {
		end := at.from
		for end < len(rows[y]) && tokenRune(rows[y][end]) {
			end++
		}
		seen += string(rows[y][at.from:end])
		at.last, at.to = y, end
		if !strings.HasPrefix(token, seen) {
			t.Fatalf("row %d, from column %d, doesn't go on with the token's %d characters before it", y, at.from, len(seen)-(end-at.from))
		}
	}
	if seen != token {
		t.Fatalf("the rows show %d of the token's %d characters", len(seen), len(token))
	}
	row := rows[at.first]
	at.gutter = at.from - 2
	at.left = at.gutter - 1
	for at.left >= 0 && row[at.left] != '│' {
		at.left--
	}
	at.right = at.from
	for at.right < len(row) && row[at.right] != '│' {
		at.right++
	}
	if row[at.gutter] != '│' || at.left < 0 || at.right == len(row) {
		t.Fatalf("row %d doesn't show the card's edges and its gutter round the token: left %d, gutter %d, right %d", at.first, at.left, at.gutter, at.right)
	}
	return at
}

type drag struct {
	name           string
	whole, trimmed bool
	block          func(at tokenAt) (a, b int)
}

func (d drag) copyOff(rows [][]rune, at tokenAt) string {
	var lines []string
	for y := at.first; y <= at.last; y++ {
		line := rows[y]
		switch {
		case d.block != nil:
			a, b := d.block(at)
			line = line[a:b]
		case d.whole:
		case y == at.first && y == at.last:
			line = line[at.from:at.to]
		case y == at.first:
			line = line[at.from:]
		case y == at.last:
			line = line[:at.to]
		}
		text := string(line)
		if d.trimmed {
			text = strings.TrimRight(text, " ")
		}
		lines = append(lines, text)
	}
	return strings.Join(lines, "\n")
}

func drags() []drag {
	ways := []drag{
		{name: "start to end"},
		{name: "whole rows", whole: true},
		{name: "a block inside the card", block: func(at tokenAt) (int, int) { return at.left + 1, at.right }},
		{name: "a block from the gutter to the right edge", block: func(at tokenAt) (int, int) { return at.gutter, at.right + 1 }},
		{name: "a block from edge to edge", block: func(at tokenAt) (int, int) { return at.left, at.right + 1 }},
		{name: "a block from just after the gutter", block: func(at tokenAt) (int, int) { return at.gutter + 1, at.right }},
	}
	var all []drag
	for _, d := range ways {
		trimmed := d
		trimmed.name, trimmed.trimmed = d.name+", trimmed", true
		all = append(all, d, trimmed)
	}
	return all
}

func TestATokenCopiedOffItsCardIsTakenWhole(t *testing.T) {
	ends := map[string]setup.Tokened{
		"unread":    {Result: setup.TokenUnread, Shown: []string{"Your OAuth token (valid for 1 year):", madeWhole, "Store this token securely. You won't be able to see it again."}},
		"not saved": {Result: setup.TokenNotSaved, Why: "write the token file: permission denied", Shown: []string{madeWhole}},
	}
	sizes := []Size{{Width: 160, Height: 37}, {Width: 160, Height: 40}, {Width: 140, Height: 37}, {Width: 120, Height: 37}, {Width: 120, Height: 40}, {Width: 100, Height: 37}}
	for name, ended := range ends {
		for _, size := range sizes {
			for _, d := range drags() {
				t.Run(fmt.Sprintf("%s, %d×%d, %s", name, size.Width, size.Height, d.name), func(t *testing.T) {
					h, steps := cardOfMadeToken(t, size.Width, size.Height, ended)
					rows := screenRows(h, size.Width)
					clip := d.copyOff(rows, locate(t, rows, madeWhole))

					got, err := steps.setup.PasteToken(t.Context(), setup.TokenFor{Account: config.NewAccount{ID: "side"}}, clip)
					if err != nil || got.Result != setup.TokenSaved {
						t.Errorf("given to setup, its line breaks in it, the copy was %v (%v, %q), want it saved", got.Result, err, got.Why)
					} else if token, err := steps.setup.Accounts.Tokens.Read("side"); err != nil || token.Reveal() != madeWhole {
						t.Errorf("given to setup, its line breaks in it, side's token file: %v, holding the token: %t; want it holding the token whole", err, err == nil && token.Reveal() == madeWhole)
					}

					h.pressAndDeliver("p")
					h.deliver(tea.PasteMsg{Content: clip})
					h.pressAndDeliver("enter")
					if h.model.paste != nil {
						_, rows := h.card()
						t.Fatalf("pasted, the card reads\n%s\nwant the token taken, the card closed", strings.Join(rows, "\n"))
					}
					if token, err := steps.setup.Accounts.Tokens.Read("personal"); err != nil || token.Reveal() != madeWhole {
						t.Errorf("pasted, personal's token file: %v, holding the token: %t; want it holding the token whole", err, err == nil && token.Reveal() == madeWhole)
					}
				})
			}
		}
	}
	t.Run("twice", func(t *testing.T) {
		h, steps := cardOfMadeToken(t, 120, 37, ends["unread"])
		rows := screenRows(h, 120)
		clip := drag{trimmed: true}.copyOff(rows, locate(t, rows, madeWhole))
		h.pressAndDeliver("p")
		h.deliver(tea.PasteMsg{Content: clip + "\n" + clip})
		h.pressAndDeliver("enter")
		if h.model.paste == nil || h.model.paste.why == "" {
			t.Fatalf("the token pasted twice, the paste card is %s, saying why: %t; want it refused", pasteSaid(h.model.paste), h.model.paste != nil && h.model.paste.why != "")
		}
		if _, err := steps.setup.Accounts.Tokens.Read("personal"); err == nil {
			t.Error("the token pasted twice, personal's token file holds a token, want nothing saved")
		}
	})
	t.Run("on the phone", func(t *testing.T) {
		h, _ := cardOfMadeToken(t, 73, 61, ends["unread"])
		if got := h.rows()[0]; got != "Make the terminal larger." {
			t.Errorf("at 73×61, the screen's first row reads %q, want it saying to make the terminal larger", got)
		}
	})
}
