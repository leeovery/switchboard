package views

import "slices"

// A choice with nothing ticked keeps everything.
func ticked[T comparable](choice []T, one T) bool {
	return len(choice) == 0 || slices.Contains(choice, one)
}

// With nothing ticked it keeps any set, even an empty one.
func tickedAny[T comparable](choice, ones []T) bool {
	return len(choice) == 0 || slices.ContainsFunc(ones, func(one T) bool { return slices.Contains(choice, one) })
}

func Ticks[T comparable](choice []T, one T) bool {
	return ticked(choice, one)
}

// It returns nil, every one, where all or none would be ticked.
func Toggled[T comparable](choice, every []T, one T) []T {
	var kept []T
	for _, each := range every {
		if (each == one) != ticked(choice, each) {
			kept = append(kept, each)
		}
	}
	if len(kept) == len(every) {
		return nil
	}
	return kept
}
