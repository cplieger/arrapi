// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"errors"
	"testing"
)

// TestContainsIgnoreCase pins the culture compare: the ASCII answer where
// every rune is certified and no match touches another rune, a refusal
// otherwise. The runes are ones Sonarr's recorded answers reject (ignored,
// or read as a letter of the needle) or certify.
func TestContainsIgnoreCase(t *testing.T) {
	for _, tc := range []struct {
		in     string
		want   bool
		refuse bool
	}{
		{in: "Show Special", want: true},
		{in: "SHOW.SPECIALS", want: true},
		{in: "Show Season 1"},
		{in: "Show Spe-cial'"},
		{in: "Show \uff33pecial"},                     // fullwidth S: ICU keeps width distinct
		{in: " (1999\u20132003)[Catal\u00e1n][PACK]"}, // en dash, a with acute
		{in: "[Grp] \u9032\u6483\u306e\u5de8\u4eba S01"},
		{in: "Show Special \u0301", want: true},  // a mark after a space ends no letter
		{in: "Show Spec\u200bial", refuse: true}, // format characters ICU ignores
		{in: "Show.S01.Sp\u061cecial", refuse: true},
		{in: "Show.S01.Spe\u180ecial", refuse: true},
		{in: "Show.S01.Sp\u0640ecial", refuse: true}, // tatweel
		{in: "Show.S01.Spe\u00adcial", refuse: true}, // soft hyphen
		{in: "Show.S01.Specia\u1ddd", refuse: true},  // a combining l that supplies the last letter
		{in: "Show.S01.\u24e2pecial", refuse: true},  // circled s
		{in: "Show.S01.Special\ufe0f", refuse: true}, // variation selector
		{in: "Show Special\u0301", refuse: true},     // a mark on the last letter
		{in: "Show \u9032Special", refuse: true},     // a match touching another rune
		{in: "Show Special\t", refuse: true},
	} {
		got, err := containsIgnoreCase(newText(tc.in), "special")
		switch {
		case tc.refuse && !errors.Is(err, errRune):
			t.Errorf("%q: %v, %v; want refused", tc.in, got, err)
		case !tc.refuse && (err != nil || got != tc.want):
			t.Errorf("%q: %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
}

// TestTailWord: a marker word may sit before at most one non-word rune, the
// one separator the rules allow, never before a run of them.
func TestTailWord(t *testing.T) {
	for lead, want := range map[string]string{
		"Part.": "Part", "Part:": "Part", "Part": "Part", ".Season ": "Season",
		"Part - ": "", " - ": "", "x": "x", "] S": "S", "EE": "EE",
	} {
		rs := []rune(lead + "2")
		l, w := tailWord(rs, 0, len(rs)-1)
		if got := string(rs[l:w]); got != want {
			t.Errorf("%q: word %q, want %q", lead, got, want)
		}
	}
}
