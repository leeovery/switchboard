package capture

import "time"

const (
	idD28C = "d28c5e17-3a9b-4f60-8c21-7e4d9b0a6f13"
	id7F3A = "7f3a0c94-5d2e-4b18-a6f7-31c8e9d24b05"
	idDB8A = "db8a71e3-9f04-4c6d-b2a8-5e1f7c39d860"
	idC61B = "c61b2f8d-04a7-4e93-9b5c-d81e6a7f2c34"
	id41E0 = "41e0b6c2-8d3f-4a71-95e4-2c7b0f9a1d68"
)

const (
	opus   = "claude-opus-5-5"
	sonnet = "claude-sonnet-5-5"
)

const (
	fiveHourKey = "5h"
	weekKey     = "7d"
	fableKey    = "7d_oi"
)

const readAgo = 4 * time.Second

func ago(now time.Time, d time.Duration) time.Time {
	return now.Add(-d)
}

// The router numbers its limits from 1 as it starts.
const personalLimit = 1

// forced is a move's ForcedBy for ofTheRun to resolve.
const forced = -1
