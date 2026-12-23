package prose

import "strconv"

var byteUnits = []string{"KB", "MB", "GB"}

// Bytes counts in units of 1,024, in six cells at most: "512 B", "1.2 MB", "482 KB".
func Bytes(n int) string {
	if n < 1000 {
		return strconv.Itoa(n) + " B"
	}
	size := 1
	for _, unit := range byteUnits {
		size *= 1024
		switch {
		case rounded(n*10, size) < 100:
			return inTenths(rounded(n*10, size), " "+unit)
		case rounded(n, size) < 1000:
			return strconv.Itoa(rounded(n, size)) + " " + unit
		}
	}
	return strconv.Itoa(rounded(n, size)) + " " + byteUnits[len(byteUnits)-1]
}
