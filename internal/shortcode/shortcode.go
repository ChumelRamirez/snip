// Package shortcode generates and validates short link codes.
package shortcode

import (
	"crypto/rand"
	"math/big"
	"regexp"
)

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// Length 7 over 62 symbols gives 62^7 ≈ 3.5 trillion codes, so random
// collisions are rare and a retry on conflict is enough.
const Length = 7

var custom = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,32}$`)

// New returns a random code using crypto/rand, so codes can't be guessed in sequence.
func New() string {
	b := make([]byte, Length)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err) // crypto/rand never fails on supported platforms
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b)
}

// ValidCustom reports whether a user-chosen code is acceptable.
func ValidCustom(code string) bool {
	return custom.MatchString(code)
}
