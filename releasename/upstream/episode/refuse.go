// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import "sort"

// refusedRune reports a rune where regexp2/v2 and .NET can read a name
// differently: one outside the BMP (.NET counts UTF-16 units, so offsets and
// .{n} differ), or one in refusedRanges, which TestRefusalTable derives from
// the letters the patterns match and the engines' word classes.
func refusedRune(r rune) bool {
	if r > 0xFFFF || (r >= 0xD800 && r <= 0xDFFF) {
		return true
	}
	i := sort.Search(len(refusedRanges), func(i int) bool { return refusedRanges[i].hi >= r })
	return i < len(refusedRanges) && refusedRanges[i].lo <= r
}

type runeRange struct{ lo, hi rune }
