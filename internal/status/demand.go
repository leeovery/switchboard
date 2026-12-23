package status

type Demand struct {
	// In Pro weeks an hour. It's the pool's fast rate if too few hours had room
	// to measure it by.
	Day float64 `json:"day"`
	// The hours with room Day is measured over, 24 at most. 0 if Day is the
	// fast rate.
	Hours float64     `json:"hours"`
	Hold  []HoldPoint `json:"hold,omitempty"`
	// Hold is the default curve, as the router has under a day of answers.
	Learning bool `json:"learning,omitempty"`
}

// Share is how much of an account's fast rate is still on it after Hours.
type HoldPoint struct {
	Hours float64 `json:"hours"`
	Share float64 `json:"share"`
}
