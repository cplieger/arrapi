// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"
)

// TestMarkedMatches: every report rule's marked pattern, which the reader
// runs, matches as its donor pattern does: the same matches, and for every
// donor group the same captures in order. The titles are the simple titles
// of every oracle name, span seed and marker witness, and of each with its
// last rune cut and with a 0 after its first digit, which move the rules'
// numeric boundaries. Every marked rule must match some title. Both run with
// the production match timeout, so a rule the added groups slow past it
// fails here too; a race build, too slow for that timeout, runs with none.
func TestMarkedMatches(t *testing.T) {
	timeout := matchTimeout
	if raceDetector {
		timeout = regexp2.DefaultMatchTimeout
	}
	v := newV4Rules(timeout)
	donors := make([]*regex, len(sonarrV4Table.reportTitle))
	for i := range sonarrV4Table.reportTitle {
		p := &sonarrV4Table.reportTitle[i]
		donors[i] = mustCompile(&pattern{expr: p.expr, opts: p.opts, line: p.line}, timeout)
	}
	names := slices.Concat(spanSeeds, markedWitnesses)
	for _, f := range []string{"sonarr-v4.tsv", "sonarr2-v4.tsv"} {
		for _, row := range readOracle(t, "sonarr-v4", f) {
			names = append(names, row.cells["title"])
		}
	}
	for _, n := range slices.Clone(names) {
		if _, size := utf8.DecodeLastRuneInString(n); size > 0 {
			names = append(names, n[:len(n)-size])
		}
		if k := strings.IndexFunc(n, isASCIIDigit); k >= 0 {
			names = append(names, n[:k+1]+"0"+n[k+1:])
		}
	}
	// Parallel shards keep a race build's run short.
	const shards = 4
	matched := make([][]bool, shards)
	t.Run("shards", func(t *testing.T) {
		for sh := range shards {
			t.Run(strconv.Itoa(sh), func(t *testing.T) {
				t.Parallel()
				matched[sh] = make([]bool, len(donors))
				for k := sh; k < len(names); k += shards {
					compareMarked(t, v, donors, names[k], matched[sh])
				}
			})
		}
	})
	for i, p := range sonarrV4Table.reportTitle {
		if p.marked != "" && !slices.ContainsFunc(matched, func(m []bool) bool { return m[i] }) {
			t.Errorf("rule line %d: no title matches it; add a witness", p.line)
		}
	}
}

// compareMarked runs every donor rule and its marked copy over name's simple
// title and records which rules matched.
func compareMarked(t *testing.T, v *v4Rules, donors []*regex, name string, matched []bool) {
	t.Helper()
	if _, refused := guard(name); refused {
		return
	}
	c := newClock(t.Context(), 0)
	ts, ok, err := v.titles(c, name)
	if err != nil {
		t.Fatalf("%q: %v", name, err)
	}
	if !ok {
		return
	}
	for i, donor := range donors {
		want, err := c.matches(donor, ts.simple)
		if err != nil {
			t.Fatalf("%q, rule line %d: donor %v", name, donor.line, err)
		}
		got, err := c.matches(v.reportTitle[i], ts.simple)
		if err != nil {
			t.Fatalf("%q, rule line %d: marked %v", name, donor.line, err)
		}
		if diff := matchDiff(donor.re, want, got); diff != "" {
			t.Errorf("%q, rule line %d: %s", name, donor.line, diff)
		}
		matched[i] = matched[i] || len(want) > 0
	}
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

// markedWitnesses are names for marked rules the oracle names never match,
// one per rule, by its donor line.
var markedWitnesses = []string{
	"1x01 1x02 Show",        // 79
	"[Grp] Show [05.5]",     // 337: the pre-substitutions rewrite a whole number in brackets
	"Season.1.05.720p.HDTV", // 410
}

// matchDiff says how two match lists differ in their matches or in any
// donor group's captures; "" when they agree.
func matchDiff(donor *regexp2.Regexp, want, got []match) string {
	if len(want) != len(got) {
		return "match count differs"
	}
	for k := range want {
		if want[k].m.RuneIndex != got[k].m.RuneIndex || want[k].m.RuneLength != got[k].m.RuneLength {
			return "match " + want[k].m.String() + " differs"
		}
		for _, name := range donor.GetGroupNames() {
			if !slices.Equal(spans(captures(want[k], name)), spans(captures(got[k], name))) {
				return "group " + name + " differs"
			}
		}
	}
	return ""
}

func spans(cs []regexp2.Capture) [][2]int {
	out := make([][2]int, len(cs))
	for i, c := range cs {
		out[i] = [2]int{c.RuneIndex, c.RuneLength}
	}
	return out
}
