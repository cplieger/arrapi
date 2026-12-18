// Package grabfail reads why an arr refused a grab from a status and the arr's own
// sentence for it, and masks the magnet links a refusal quotes. The transport calls
// it on the raw answer, before it presents Message and Body.
package grabfail

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/arrapi/v4"
)

// The sentences Sonarr's and Radarr's ReleaseController write for a refused grab
// (Sonarr.Api.V3 and Sonarr.Api.V5 Release, Radarr.Api.V3 Indexers).
const (
	notCached    = "Couldn't find requested release in cache, try searching again"
	unmappedHead = "Unable to "
	unmappedTail = ", will need to be manually provided"
	unavailable  = "Getting release from indexer failed"
)

// Reason is the refusal an arr's answer to a grab spells with status code and its
// raw, trimmed message msg; 0 when they are not an arr's refusal.
func Reason(code int, msg string) arrapi.GrabReason {
	switch {
	case code == http.StatusNotFound && msg == notCached:
		return arrapi.GrabNotCached
	case code == http.StatusNotFound && strings.HasPrefix(msg, unmappedHead) && strings.HasSuffix(msg, unmappedTail):
		return arrapi.GrabUnmapped
	case code == http.StatusConflict && (msg == unavailable || strings.HasPrefix(msg, unavailable+": ")):
		return arrapi.GrabUnavailable
	}
	return 0
}

// Sonarr 5's 409 quotes its download error, and one quotes the release's magnet link,
// whose announce URL can hold a tracker's passkey (NzbDrone.Core TorrentClientBase).
const (
	magnetScheme = "magnet:"
	// No byte of the mask is in an API key's alphabet, so it cannot spell the key the
	// transport removes after it.
	magnetMask = "[***]"
)

// MaskText replaces the decoded text s from its first magnet scheme, in any ASCII
// case (RFC 3986 section 3.1), to its end with the mask. No byte ends the mask early:
// the quoted link is one MagnetLink.Parse refused, so it can hold a space, a quote or
// a line break.
func MaskText(s, key string) string {
	for i := range len(s) {
		if schemeAt(s[i:]) {
			return s[:backOver(s, i, key)] + magnetMask
		}
	}
	return s
}

// schemeAt reports whether s starts with the magnet scheme in any ASCII case.
func schemeAt(s string) bool {
	if len(s) < len(magnetScheme) {
		return false
	}
	for k := range len(magnetScheme) {
		if lowerByte(s[k]) != magnetScheme[k] {
			return false
		}
	}
	return true
}

// MaskBody is MaskText for the raw JSON text s, a cut, malformed or non-JSON one
// included: the scheme starts at the first unit sequence that spells it, a unit being
// one byte or one escape, so a \\u006d is an escaped backslash and a "u006d", never an
// escaped "m". The cut moves back over a key occurrence in the raw bytes or in the
// units, so an escape never hides a key fragment from it.
func MaskBody(s, key string) string {
	window := max(len(key)-1, 0) // the units before the cut a key occurrence across it starts in
	var starts []int
	var units []byte
	for i := 0; i < len(s); {
		if spellsScheme(s[i:]) {
			return s[:min(backOver(s, i, key), unitsBack(s, i, starts, units, key))] + magnetMask
		}
		b, n := unit(s[i:])
		starts, units = append(starts, i), append(units, b)
		if len(starts) > 2*window {
			starts = append(starts[:0], starts[len(starts)-window:]...)
			units = append(units[:0], units[len(units)-window:]...)
		}
		i += n
	}
	return s
}

// unitsBack is the raw offset the cut at i moves back to over each key occurrence the
// units spell across it; starts and units are the raw offsets and values of the units
// before i, at least the last len(key)-1 of them.
func unitsBack(s string, i int, starts []int, units []byte, key string) int {
	if key == "" {
		return i
	}
	cut := len(units)
	for at, k := i, 0; at < len(s) && k < len(key); k++ {
		b, n := unit(s[at:])
		starts, units = append(starts, at), append(units, b)
		at += n
	}
	return starts[backOver(string(units), cut, key)]
}

// spellsScheme reports whether the units s starts with spell the magnet scheme in any
// ASCII case.
func spellsScheme(s string) bool {
	for k := range len(magnetScheme) {
		if s == "" {
			return false
		}
		b, n := unit(s)
		if lowerByte(b) != magnetScheme[k] {
			return false
		}
		s = s[n:]
	}
	return true
}

// unit is the first unit of the non-empty s and its length in bytes: a \uXXXX escape
// of an ASCII byte reads as that byte and of any other value as 0, any other escape as
// its second byte, and any other byte as itself.
func unit(s string) (b byte, n int) {
	if s[0] != '\\' || len(s) < 2 {
		return s[0], 1
	}
	if s[1] != 'u' || len(s) < 6 {
		return s[1], 2
	}
	v, err := strconv.ParseUint(s[2:6], 16, 16)
	switch {
	case err != nil:
		return s[1], 2
	case v > 0x7f:
		return 0, 6
	}
	return byte(v), 6
}

// backOver is i moved back to the start of each key occurrence in s that runs across
// it, so the text kept before i never ends in a key fragment the transport's
// redaction, which matches whole occurrences, would miss.
func backOver(s string, i int, key string) int {
	var at []int
	for from := 0; key != ""; {
		k := strings.Index(s[from:], key)
		if k < 0 || from+k >= i {
			break
		}
		at = append(at, from+k)
		from += k + 1
	}
	for _, start := range slices.Backward(at) {
		if i < start+len(key) {
			i = start
		}
	}
	return i
}

func lowerByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
