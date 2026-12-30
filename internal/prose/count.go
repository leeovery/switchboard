package prose

import (
	"fmt"
	"math"
	"strconv"
)

// Tokens is as brief as "958", "5.4k", "958k", "5.7M", "1.5B" or "12B", a half rounded up.
func Tokens(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n)
	case rounded(n, 100) < 100:
		return inTenths(rounded(n, 100), "k")
	case rounded(n, 1000) < 1000:
		return strconv.Itoa(rounded(n, 1000)) + "k"
	case rounded(n, 100_000) < 10_000:
		return inTenths(rounded(n, 100_000), "M")
	case rounded(n, 100_000_000) < 100:
		return inTenths(rounded(n, 100_000_000), "B")
	}
	return strconv.Itoa(rounded(n, 1_000_000_000)) + "B"
}

func TokensWidest() string {
	return Tokens(999_900_000)
}

// Characters is always in thousands to a tenth: "0.8k", "958.3k".
func Characters(n int) string {
	return inTenths(rounded(n, 100), "k")
}

func rounded(n, unit int) int {
	return (n + unit/2) / unit
}

func inTenths(n int, unit string) string {
	return strconv.Itoa(n/10) + "." + strconv.Itoa(n%10) + unit
}

// Millions is "4.2M", "615M" or "1.06B".
func Millions(n int) string {
	millions := float64(n) / 1e6
	switch {
	case math.Round(millions*10) < 1000:
		return fmt.Sprintf("%.1fM", millions)
	case math.Round(millions) < 1000:
		return fmt.Sprintf("%.0fM", millions)
	}
	return fmt.Sprintf("%.2fB", millions/1000)
}

// Thousands is "950", "1k" or "1.25k".
func Thousands(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return strconv.FormatFloat(float64(n)/1000, 'f', -1, 64) + "k"
}

func Times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprint(n) + " times"
}

var numberWords = []string{"none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}

// Number is "none" to "ten" in words, then figures.
func Number(n int) string {
	if n >= 0 && n < len(numberWords) {
		return numberWords[n]
	}
	return fmt.Sprint(n)
}

// Counted is "1 week" or "1,240 requests": noun's plural must take an s.
func Counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return Grouped(n) + " " + noun + "s"
}

func DaysLeft(n int) string {
	if n == 0 {
		return "last day"
	}
	return Counted(n, "day") + " left"
}

func CountedWithin(n, most int, noun string) string {
	if n > most {
		return GroupedWithin(n, most) + " " + noun + "s"
	}
	return Counted(n, noun)
}

func CountedOr(n int, noun, zero string) string {
	if n == 0 {
		return zero
	}
	return Counted(n, noun)
}

func SessionCount(n int) string {
	return CountedOr(n, "session", "no sessions")
}

func GroupedWithin(n, most int) string {
	if n > most {
		return Grouped(most) + "+"
	}
	return Grouped(n)
}

func Grouped(n int) string {
	return withThousands(strconv.Itoa(n))
}

var firstTen = []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth"}

// Ordinal is "second", or "22nd" past the tenth.
func Ordinal(n int) string {
	if n >= 1 && n <= len(firstTen) {
		return firstTen[n-1]
	}
	suffix := "th"
	if n/10%10 != 1 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return Grouped(n) + suffix
}
