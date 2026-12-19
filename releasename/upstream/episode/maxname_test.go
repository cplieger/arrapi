// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"strings"
	"testing"
)

// maxLenName is unit repeated after head, cut so that tail ends the name at
// exactly MaxNameLen bytes.
func maxLenName(head, unit, tail string) string {
	n := MaxNameLen - len(head) - len(tail)
	return head + strings.Repeat(unit, n/len(unit)+1)[:n] + tail
}

// maxLenNames are names of exactly MaxNameLen bytes, read and near misses,
// with each set's outcome: v5 reads each near miss as a season title
// (ParseSeasonTitle keeps a bracket-free title).
var maxLenNames = []struct {
	name   string
	v4, v5 Outcome
}{
	{maxLenName("", "Show.Name.", ".S01E05.720p"), OutcomeRead, OutcomeRead},
	{maxLenName("", "Show.Name.", ".S01E"), OutcomeNoReading, OutcomeRead},
	{maxLenName("[Grp] ", "Show Name ", " - 05 [1080p]"), OutcomeRead, OutcomeRead},
	{maxLenName("[Grp] ", "Show Name ", " - 0"), OutcomeNoReading, OutcomeRead},
	{strings.Repeat("a", MaxNameLen), OutcomeNoReading, OutcomeRead},
}

// TestMaxLenNames reads maxLenNames on both sets with no match timeout and no
// set budget, so a slow or race runner cannot turn a reading into a budget
// refusal; timing_test.go holds the same names to the production limits.
func TestMaxLenNames(t *testing.T) {
	for _, tc := range maxLenNames {
		if len(tc.name) != MaxNameLen {
			t.Fatalf("%q is %d bytes", tc.name, len(tc.name))
		}
		for set, want := range map[Set]Outcome{SetSonarrV4: tc.v4, SetSonarrV5: tc.v5} {
			if got := readSet(t.Context(), set, unbounded[set], tc.name, 0); got.Outcome != want {
				t.Errorf("%v %q: outcome %v %v, want %v", set, tc.name, got.Outcome, got.Refusal, want)
			}
			if key, err := titleKeyOf(t.Context(), unbounded[set], tc.name, 0); err != nil || key == "" {
				t.Errorf("%v %q: TitleKey %q, %v", set, tc.name, key, err)
			}
		}
	}
}
