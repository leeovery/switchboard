package views

import (
	"fmt"
	"testing"
)

func metOfSeeds(t *testing.T, seeds uint64, check func(t *testing.T, seed uint64, met map[string]bool)) map[string]bool {
	t.Helper()
	each := make([]uint64, seeds)
	for i := range each {
		each[i] = uint64(i)
	}
	return metOfEachSeed(t, each, check)
}

func metOfEachSeed(t *testing.T, seeds []uint64, check func(t *testing.T, seed uint64, met map[string]bool)) map[string]bool {
	t.Helper()
	mets := make([]map[string]bool, len(seeds))
	t.Run("seeds", func(t *testing.T) {
		for i, seed := range seeds {
			mets[i] = make(map[string]bool)
			t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
				t.Parallel()
				check(t, seed, mets[i])
			})
		}
	})
	met := make(map[string]bool)
	for _, m := range mets {
		for moment, ok := range m {
			met[moment] = met[moment] || ok
		}
	}
	return met
}
