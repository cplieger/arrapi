// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// The budgets are the production build's, which a race build is too slow
// for; CI runs this file through the module's .go-test-tags.

//go:build episode_timing && !race

package episode

import (
	"strings"
	"testing"
)

// TestReadLongNames reads long names near MaxNameLen, read and near misses,
// on both sets with the production match timeout and set budget: none may run
// out of time. v5 reads each near miss as a season title (ParseSeasonTitle
// keeps a bracket-free title).
func TestReadLongNames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		v4, v5 Outcome
	}{
		{strings.Repeat("Show.Name.", 48) + "S01E05.720p", OutcomeRead, OutcomeRead},
		{strings.Repeat("Show.Name.", 49) + "S01E", OutcomeNoReading, OutcomeRead},
		{"[Grp] " + strings.Repeat("Show Name ", 48) + "- 05 [1080p]", OutcomeRead, OutcomeRead},
		{"[Grp] " + strings.Repeat("Show Name ", 49) + "- 0", OutcomeNoReading, OutcomeRead},
	} {
		for set, want := range map[Set]Outcome{SetSonarrV4: tc.v4, SetSonarrV5: tc.v5} {
			if got := Read(t.Context(), set, tc.name); got.Outcome != want {
				t.Errorf("%v, %d bytes: outcome %v %v, want %v", set, len(tc.name), got.Outcome, got.Refusal, want)
			}
		}
		if key, err := TitleKey(t.Context(), SetSonarrV5, tc.name); err != nil || key == "" {
			t.Errorf("TitleKey, %d bytes: %q, %v", len(tc.name), key, err)
		}
	}
}

// TestMarkedMatchesInBudget is TestMarkedMatches with the production match
// timeout, run serially so no other shard competes for the CPU: a rule the
// slot groups slow past the timeout fails.
func TestMarkedMatchesInBudget(t *testing.T) {
	markedMatches(t, matchTimeout, 1)
}
