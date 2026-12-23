package identity

import (
	"crypto/sha256"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
)

const (
	idLength = 4
	// So no id reads as a number.
	letters    = "abcdefghijklmnopqrstuvwxyz"
	characters = "0123456789" + letters
	// With about a million ids and few held, this many held in a row means the
	// draw isn't random.
	mostDraws = 100
)

// The same on every Mac, being spelled from the organization's SHA-256, unless
// that's held.
func (r Record) Derive(organization string, configured []string) string {
	if e, ok := r.ByOrganization(organization); ok {
		return e.ID
	}
	return spelledFrom(organization, func(id string) bool { return !r.clashes(id, configured) })
}

func spelledFrom(seed string, free func(id string) bool) string {
	sum := sha256.Sum256([]byte(seed))
	for length := idLength; ; length++ {
		if id := spell(sum[:], length); free(id) {
			return id
		}
	}
}

func (r Record) Random(rand io.Reader, configured []string) (string, error) {
	drawn := make([]byte, sha256.Size)
	for range mostDraws {
		if _, err := io.ReadFull(rand, drawn); err != nil {
			return "", fmt.Errorf("draw a random id: %w", err)
		}
		if id := spell(drawn, idLength); !r.clashes(id, configured) {
			return id, nil
		}
	}
	return "", fmt.Errorf("draw a random id: each of %d drawn is held already", mostDraws)
}

func (r Record) NewPoolID(rand io.Reader, configured []string) (string, error) {
	return r.Random(rand, configured)
}

// As far as can be told: the record holds any shorter ones.
func Spells(organization, id string) bool {
	sum := sha256.Sum256([]byte(organization))
	return len(id) >= idLength && strings.EqualFold(id, spell(sum[:], len(id)))
}

func WellFormed(id string) bool {
	return wellFormed(id)
}

func (r Record) clashes(id string, configured []string) bool {
	_, pooled := r.PoolByID(id)
	return !wellFormed(id) || pooled || containsFold(configured, id) || slices.ContainsFunc(r.Accounts, func(e Entry) bool {
		return strings.EqualFold(e.ID, id) || strings.EqualFold(e.Was, id)
	})
}

// Ids are compared ignoring case throughout, as macOS ignores it in the token
// files' names.
func containsFold(ids []string, id string) bool {
	return slices.ContainsFunc(ids, func(held string) bool { return strings.EqualFold(held, id) })
}

// The number is read a place at a time from its lowest, the first character a
// letter. Past what b holds, the places are zeros.
func spell(b []byte, length int) string {
	n := new(big.Int).SetBytes(b)
	place := new(big.Int)
	id := make([]byte, length)
	for i := range id {
		chars := characters
		if i == 0 {
			chars = letters
		}
		n.DivMod(n, big.NewInt(int64(len(chars))), place)
		id[i] = chars[place.Int64()]
	}
	return string(id)
}

func wellFormed(id string) bool {
	return len(id) >= idLength && strings.IndexByte(letters, id[0]) >= 0 &&
		strings.Trim(id, characters) == "" && !strings.EqualFold(id, config.ReservedID)
}
