// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"errors"
	"testing"
)

// TestContainsIgnoreCase pins the culture compare: the plain answer where
// ICU's InvariantCultureIgnoreCase gives the same one, a refusal where an
// ignored, compatibility or combining rune could make ICU answer otherwise.
func TestContainsIgnoreCase(t *testing.T) {
	for _, tc := range []struct {
		in     string
		want   bool
		refuse bool
	}{
		{in: "Show Special", want: true},
		{in: "SHOW.SPECIALS", want: true},
		{in: "Show Season 1"},
		{in: "Show Spec\u200bial", refuse: true}, // a format character ICU ignores
		{in: "Show \uff33pecial", refuse: true},  // a fullwidth letter ICU matches
		{in: "Show Special\u0301", refuse: true}, // a mark on the last letter
		{in: "Show Special\uff9e", refuse: true}, // a mark only after NFKC
		{in: "Show Special \u0301", want: true},  // a mark after a space ends no letter
	} {
		got, err := containsIgnoreCase(newText(tc.in), "special")
		if tc.refuse != errors.Is(err, errRune) || (!tc.refuse && got != tc.want) {
			t.Errorf("%q: %v, %v; want %v, refused %v", tc.in, got, err, tc.want, tc.refuse)
		}
	}
}
