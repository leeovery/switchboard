package dashboard

import (
	"strings"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func (f Frame) accountsHelp() []helpPart {
	if f.Accounts.Alone() {
		return []helpPart{f.valueHelp(), f.detailHelp(), tokensHelp()}
	}
	return []helpPart{f.compareHelp(), f.valueHelp(), allAccountsHelp(), f.detailHelp(), tokensHelp()}
}

func tokensHelp() helpPart {
	return helpPart{
		heading: accountsHeading(AccountsTokens),
		says: []line{
			said("The period's tokens as ccusage reports them, split by what ccusage can't split by: the account. The whole " +
				"period's row leads, named for it, its figures its rows' summed, but its models, each counted once, and its " +
				"worth set against what the plans cost over the period. Under it come its rows, newest first: a day each over " +
				"this week and 30 days, a week each over 12 weeks and a month each over 12 months, each set against what the " +
				"plans cost over it, as its words name it: a whole day's, week's or month's price, but for one that begins " +
				"part-way through, as the oldest month at 12 months or the one the ledger began in, priced by its days from " +
				"then. Today is the period's row alone."),
			said("Its columns are ccusage's: input; output; cache write, both lifetimes' writes together; cache read; and " +
				"total, the four kinds. Worth and against its price are as VALUE has them, and against its price is over the " +
				"plans known where some aren't, as it says. A model of quota checks alone wasn't used, so has no row."),
			said("`v` splits each row by account, by model, each version at its own price, by both, by who asked, or not at " +
				"all. The rows fill the screen to the footnote, scrolling a row at a time."),
			said("Who asked is: subagents, the agents Claude starts, workflows' among them; conversations, your own turns; " +
				"side requests, which Claude Code sends by itself, such as to say what a subagent is doing, to check an action in " +
				"auto mode or to search the web; compactions, which sum up a long conversation to make it shorter; and unknown, " +
				"requests from before mid-October 2026, and any since that didn't say. Under against its price, or under share " +
				"where that doesn't fit, each asker has its share of the period's worth, counting only what has a price."),
			said("Under the whole period's rows, a line says what its worth went on. The cache is the conversation so far, kept " +
				"so Claude can read it again cheaply. Re-reading is the cache read column, the context Claude reads again on " +
				"each request; cache writes are the cache write column, what's added to the cache; output is what Claude writes " +
				"back; and new input is the input column, what Claude reads that isn't in the cache. Web searches, charged by the " +
				"search, join them where they come to 1% or more and the line has room."),
		},
	}
}

func (f Frame) compareHelp() helpPart {
	focus := " `←` and `→` move the focus along the columns, scrolling them past as many as fit, all accounts staying " +
		"put at the right; `enter` opens the account focused in Detail, and `esc` ends the focus."
	charts := " WEEKS is how full each of its weeks got, at least the last eight, or every week the period begins where " +
		"there are more, a month its fullest week at 12 months; a dotted line marks the cap of an account that keeps " +
		"a reserve, and the axis marks this week, so far, where this week shows. Under them, how many of those weeks it hit its limit in, " +
		"and what they had left at a reset, on average; all accounts says how many weeks some account was short. " +
		"WORTH is what its use was worth at API prices over the period, in the finest buckets that fit, its peak " +
		"under it: the accounts share one scale, so their columns compare, and all accounts has its own."
	if !f.CompareWide() {
		focus = ""
	}
	return helpPart{
		heading: accountsHeading(AccountsCompare),
		says: []line{
			said("A column an account, in the config's order, and all accounts last; " +
				"under each name, at now, how the account stands with the router, in a word." + focus),
			said("WEEK USED is each account's week window as switchboard usage draws it, its cap and even pace marked, " +
				"as it stands now. BY MODEL is each account's share of use over the period, a " +
				"row a version, its tokens weighed as worth weighs them, so cache reads, which run to millions and cost " +
				"little, count for little." + charts),
			said("ACTIVITY counts the period's requests; the sessions served, each counted once, however many days and " +
				"accounts it ran on; and the sessions moved onto each account and off it. LIMITS counts the limits each hit, " +
				"by window; the time it spent at its cap or at a limit; and what its week had left as it last reset, 100% " +
				"less the peak of the week that ended last, naming the day it ran out where it did. VALUE gives each " +
				"account's plan and its price a month, and its extra usage."),
		},
		glyphs: statesHelp(),
	}
}

func statesHelp() []glyph {
	var glyphs []glyph
	for s := status.StateOpen; s <= status.StateNotRead; s++ {
		glyphs = append(glyphs, glyph{drawn: stateWord(s), means: s.Means()})
	}
	return glyphs
}

const periodsRun = "The periods are never billing months, as switchboard knows no renewal date: a period is a length and the " +
	"day it ends on. Today is that day, this week its week, 30 days and 12 months run back from it, and 12 weeks over its " +
	"week and the 11 before. The period that reaches today is now; any other is past, and its when shows in its own colour."

func pastLeaves(alone bool) string {
	if alone {
		return "In a past period, what tells now leaves: the account's state, its token line, USAGE and SESSIONS. " +
			"LATELY tells its events up to the period's end."
	}
	return "In a past period, what tells now leaves: the accounts' states, the token lines, WEEK USED, USAGE " +
		"and SESSIONS. LATELY tells each account's events up to the period's end."
}

func dialStepped() string {
	return "The heading's right names the period's range between `-` and `+`, and when it is between `<` and `>`, as " +
		"`- 30 days +  < to 1 Sep >`. `-` and `+` step through " + prose.List(views.RangeNames()) + ", keeping the " +
		"period's last day, `=` as `+`; `<` and `>` step back and on in time, a period at a time, `<` stopping at the " +
		"ledger's first day and `>` at now; each sign is faint where it stops, and a click on it steps as its key does; " +
		"and `n` goes back to now"
}

func (f Frame) valueHelp() helpPart {
	asOf, plans := "", " An account without a plan has none."
	if page := f.Accounts.Page; page != nil {
		asOf = " as of " + pricesDated(page.PricesAsOf)
	}
	if !f.Accounts.Alone() {
		plans = " An account without a plan has none, and all accounts sums the plans it knows, its ratio counting only " +
			"their accounts' worth and saying how many plans it knows where it doesn't know them all, as the worth " +
			"beside it is every account's."
	}
	var drawn []string
	for _, v := range f.Accounts.views() {
		drawn = append(drawn, accountsViews[v])
	}
	shared := ", " + prose.List(drawn) + " sharing the period, the one Projects and Sessions' List share."
	more, less := 4.0, 0.6
	return helpPart{
		heading: "VALUE",
		says: []line{
			said("Worth at API prices is what the same tokens would have cost through the API, each version at its own " +
				"prices, at the price table's prices" + asOf + ", worked out as it's read. A + after it is part of it unpriced, " +
				"of a model the price table doesn't know or of requests that went upstream without their usage; unpriced, " +
				"all of it."),
			said("Against its price is that worth over what the plans cost over the same period, a plan's price a month " +
				"prorated: a day 12/365 of a month, a week 12/52, 30 days a month, 12 weeks twelve weeks' and 12 months twelve " +
				"months', a period still " +
				"running priced whole, and one the ledger began part-way through priced from its first day." + plans +
				" An account added part-way shows what was recorded of it, priced against the whole period."),
			said("Extra usage is on where Claude bills past the plan's limit, and off where the limit holds."),
			said(periodsRun + " " + dialStepped() + shared + " " + pastLeaves(f.Accounts.Alone())),
		},
		glyphs: []glyph{
			{drawn: line{{"$184", secondaryInk}, {views.PartUnpriced, faintInk}}, means: "worth, part of it unpriced"},
			{drawn: againstSaid(&more), means: "against its price at 1× or more: the plans more than paid for"},
			{drawn: againstSaid(&less), means: "under 1×: worth less than the plans cost"},
			{drawn: line{noFigure}, means: "nothing recorded, as on a fresh install, or not known"},
		},
	}
}

func allAccountsHelp() helpPart {
	return helpPart{
		heading: "ALL ACCOUNTS",
		says: []line{
			said("Every configured account, always, whatever is pinned, at its limit or refused: its totals count them all, " +
				"a session served by two of them counted once. A window's use is the mean of theirs and its pace the mean " +
				"of their paces, and its room, as 1.2 of 3 left, the sum of what each has left of it, to its limit. Its " +
				"accounts' states are counted, as 2 open · 1 at cap, or where that's too wide, how many are open, pressure " +
				"counting as open."),
			said("It isn't the pool, the accounts new sessions can go to now, each to its cap, which only the Overview " +
				"shows: an account's state on Accounts is its own."),
			said("In Detail, it has no BY DAY, and WEEKS gives a band of each account's week peaks, all accounts' first, " +
				"each week's peak the mean of theirs, the cap's level marked where an account keeps a reserve; at each " +
				"band's right, how many of the period's whole weeks or those shown, whichever are more, it hit its limit in, " +
				"or of all accounts how many some account was short, and what they left at a reset, on average. Where " +
				"Detail is stacked, as on a phone, a table gives the same, a row an account."),
		},
	}
}

func (f Frame) detailHelp() helpPart {
	var says []line
	if !f.Accounts.Alone() {
		says = append(says, said("The list chooses the account the panel shows, or all accounts, with `↑` and `↓`."))
	}
	sessions := "At now, with sessions running on the account, SESSIONS lists them: `→` takes the choice into them and `←` back, " +
		"`↑` and `↓` select one there, and `enter` opens its page, from the list too."
	atCap := "a week it hit its limit, or of all accounts, a week some account did"
	if f.Accounts.Alone() {
		sessions = "At now, with sessions running on it, SESSIONS lists them: `↑` and `↓` select one, and `enter` opens its page."
		atCap = "a week it hit its limit"
	}
	return helpPart{
		heading: accountsHeading(AccountsDetail),
		says: append(says,
			said("At now, the head says how the account stands with the router, and where new sessions go. Above the rule, USAGE "+
				"is now, every window read as switchboard usage reads them; THIS WEEK, named for the period, and BY MODEL "+
				"are the period's, THIS WEEK counting its requests and the limits it hit, by window, beside its plan, its "+
				"worth against its price, and whether its extra usage is on. Below the rule, BY DAY and WEEKS cover the "+
				"weeks it names, as many as fit across the panel, the period's own at least where they fit, and never "+
				"fewer than six; at 12 months the newest, saying how many more there are. In a past period, the head "+
				"names the account alone, and where Detail is wide, THIS WEEK stands beside BY MODEL."),
			said("BY DAY shades each day by how much of its week the account used that day, in YEAR's five shades, on "+
				"the account's own scale: each a quarter of its active days."),
			said("WEEKS gives each week's peak, the use read just before the reset that ended it, and this week's, its "+
				"highest so far, where this week shows. Under them, how many of the period's whole weeks or those shown, whichever are more, it "+
				"hit its limit in, and what they left at a reset, on average."),
			said("WORTH is what its use was worth at API prices over the period, across the panel, in the finest buckets "+
				"that fit, its peak under it. LATELY tells every event the router has for the account, in a past period "+
				"those up to its end, newest first, down to the key line, and the rest scrolls."),
			said(sessions),
		),
		glyphs: append(shadesHelp("a day", "days", f.byDaySwatch),
			glyph{drawn: f.daySwatch(dayInk(2), 2, true, f.detailDays()), means: daysLimitNote},
			glyph{drawn: dayToCome(f.detailDays()), means: "a day still to come"},
			glyph{drawn: line{{atItsCap, exhaustedInk}}, means: atCap},
		),
	}
}

func (f Frame) byDaySwatch(level int) line {
	return f.daySwatch(dayInk(level), level, false, f.detailDays())
}

func accountsHeading(v AccountsView) string {
	return strings.ToUpper(accountsViews[v])
}
