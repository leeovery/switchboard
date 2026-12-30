package pace

import "time"

const (
	// How far over or under what the pool can take its last hour's use must be, as
	// a share of what it can take. A Pro week's worth is only good to about 5%, so a
	// tighter overGap would ask sessions of a pool that isn't over.
	overGap  = 0.05
	underGap = 0.10
	// How long the pool must lean one way before sessions are told.
	stands = 30 * time.Minute
	// The least time between two tellings of a session, of either kind.
	apart = time.Hour
	// How old a judgement can be told of. Judge is for each minute, but none comes
	// while a Mac sleeps, nor for up to a minute after.
	fresh = 2 * time.Minute
	// The least a long-running session uses in each of the last two hours, as a
	// share of the largest account an hour.
	longRunning = 0.002
	// The most and the least a session is asked to cut at once, as shares of its use.
	mostCut  = 0.25
	leastCut = 0.03
	// A Pro week's worth isn't known under worthLeast of the largest account's week.
	worthLeast = 0.03
)

// WorthOver is how much of the largest account's week a worth is measured over.
const WorthOver = 0.10

// RecentMinutes is how long a pool's recent use is measured over.
const RecentMinutes = 20

const (
	hour minute = 60
	// How far back the pool's sums go, and a session's.
	poolSpan    = 24 * hour
	sessionSpan = 2 * hour
)
