// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"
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
		{in: "Show \u1de4pecial"},       // a combining s joins the space before it
		{in: "Show \u9032\u1de4pecial"}, // or the letter before it
		{in: "Show \u9032\u0301 Special", want: true},
		{in: "Show\t\u1de4pecial", refuse: true}, // after a control it starts its own grapheme
		{in: "Show \u2028\u1de4pecial", refuse: true},
		{in: "\u1de4pecial", refuse: true},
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

// TestMarkerWords holds markerWords to the report rules: every word a rule
// writes (outside group names, escapes and classes) is a marker word or one
// of notMarkers, and every marker word but the [ex]{1,2} runs is in a rule.
func TestMarkerWords(t *testing.T) {
	// notMarkers are the rules' words that mark no number before it: a
	// release flag, a word after the number (05 Bolum), the number itself
	// (Part One), or a lookahead letter.
	notMarkers := []string{
		"b", "blm", "l", "m", "complete", "extras", "mkv", "ova", "ovd", "special", "sp", "subpack",
		"v", "i", "p", "en", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	}
	runs := []string{"ee", "xe", "xx", "ex"}
	seen := map[string]bool{}
	for _, p := range sonarrV4Table.reportTitle {
		for _, w := range patternWords(p.expr) {
			w = strings.ToLower(w)
			seen[w] = true
			if _, ok := markerWords[w]; !ok && !slices.Contains(notMarkers, w) {
				t.Errorf("rule line %d writes %q: add it to markerWords or notMarkers", p.line, w)
			}
		}
	}
	for w := range markerWords {
		if !seen[w] && !slices.Contains(runs, w) {
			t.Errorf("marker word %q is in no report rule", w)
		}
	}
	for _, w := range notMarkers {
		if !seen[w] {
			t.Errorf("not-marker %q is in no report rule", w)
		}
	}
}

// patternWords lists the letter runs a .NET pattern writes as literals.
func patternWords(expr string) []string {
	rs := []rune(expr)
	var out []string
	for i := 0; i < len(rs); {
		switch {
		case rs[i] == '\\':
			i += escapeLen(rs[i:])
		case rs[i] == '[':
			i += classLen(rs[i:])
		case strings.HasPrefix(string(rs[i:]), "(?<") && i+3 < len(rs) && rs[i+3] != '=' && rs[i+3] != '!':
			i += strings.IndexRune(string(rs[i:]), '>') + 1
		case unicode.IsLetter(rs[i]):
			j := i
			for j < len(rs) && unicode.IsLetter(rs[j]) {
				j++
			}
			out = append(out, string(rs[i:j]))
			i = j
		default:
			i++
		}
	}
	return out
}

// escapeLen is the length of the escape at rs[0]: \k<name>, \p{Name},
// \uXXXX, or a backslash and one rune.
func escapeLen(rs []rune) int {
	s := string(rs)
	switch {
	case strings.HasPrefix(s, `\k<`):
		return len([]rune(s[:strings.IndexRune(s, '>')+1]))
	case strings.HasPrefix(s, `\p{`), strings.HasPrefix(s, `\P{`):
		return len([]rune(s[:strings.IndexRune(s, '}')+1]))
	case strings.HasPrefix(s, `\u`):
		return 6
	}
	return 2
}

// classLen is the length of the character class at rs[0], brackets included.
func classLen(rs []rune) int {
	j := 1
	if j < len(rs) && rs[j] == '^' {
		j++
	}
	if j < len(rs) && rs[j] == ']' {
		j++
	}
	for j < len(rs) && rs[j] != ']' {
		if rs[j] == '\\' {
			j++
		}
		j++
	}
	return j + 1
}
