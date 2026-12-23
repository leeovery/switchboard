package views

// Asking, throttled and refused all count as waiting.
func (a Activity) Waiting() bool {
	return a.Doing == Asking || a.Doing == Throttled || a.Doing == Refused
}
