package proxmox

import (
	"math"
	"strconv"
	"strings"
)

// number is a number as Proxmox writes it: its API is made of Perl, where a number can turn
// into a text and back. What is no number at all is 0, as one odd field must not cost the rest.
type number float64

// UnmarshalJSON takes numbers, texts with a number in them, and booleans.
func (n *number) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if text == "true" {
		*n = 1

		return nil
	}

	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		value = 0
	}

	*n = number(value)

	return nil
}

// maxWhole is the largest number that a browser reads exactly.
const maxWhole = 1 << 53

// whole is the number without a fraction, and never negative.
func (n number) whole() int64 {
	switch value := float64(n); {
	case value <= 0:
		return 0
	case value >= maxWhole:
		return maxWhole
	default:
		return int64(value)
	}
}
