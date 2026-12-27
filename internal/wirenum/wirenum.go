// Package wirenum reads the numbers of a Sonarr or Radarr answer as arrapi gives them.
package wirenum

import (
	"math"
	"slices"
)

// IDs merges an id list and a single id: the list's ids in order without repeats, then
// one when it is 1 or more and not listed; nil when that leaves none.
func IDs(list []int, one int) []int {
	var out []int
	for _, id := range list {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if one >= 1 && !slices.Contains(out, one) {
		out = append(out, one)
	}
	return out
}

// Bytes converts a size, a C# decimal decoded as float64, to bytes: 0 for NaN and
// anything not above 0, math.MaxInt64 from 2^63 up, where int64(v) is
// implementation-defined, else v rounded.
func Bytes(v float64) int64 {
	switch {
	case math.IsNaN(v) || v <= 0:
		return 0
	case v >= float64(math.MaxInt64):
		return math.MaxInt64
	default:
		return int64(math.Round(v))
	}
}
