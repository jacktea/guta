package vault

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"time"
)

const crockfordBase32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var nodeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// NewID returns a 26-character ULID (48-bit millisecond timestamp + 80 random bits).
func NewID(now time.Time) (string, error) {
	var raw [16]byte
	ms := uint64(now.UTC().UnixMilli())
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)
	if _, err := rand.Read(raw[6:]); err != nil {
		return "", fmt.Errorf("vault: generate id randomness: %w", err)
	}
	return encodeULID(raw), nil
}

func encodeULID(raw [16]byte) string {
	out := make([]byte, 0, 26)
	var acc uint32
	bits := uint(2) // leading 2 zero bits so 128 bits map to 26 base32 chars
	for _, b := range raw {
		acc = (acc << 8) | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out = append(out, crockfordBase32[(acc>>bits)&0x1f])
			if bits == 0 {
				acc = 0
			} else {
				acc &= (1 << bits) - 1
			}
		}
	}
	if bits > 0 {
		out = append(out, crockfordBase32[(acc<<(5-bits))&0x1f])
	}
	return string(out)
}

// IsValidNodeID reports whether id is safe to use as a node identifier and filename stem.
func IsValidNodeID(id string) bool {
	return nodeIDPattern.MatchString(id)
}

// NodeFilename returns the stable on-disk filename for a node ID.
func NodeFilename(id string) string {
	return id + NodeFileSuffix
}
