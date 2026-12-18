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
// with the production match timeout and set budget: none may run out of
// time.
func TestReadLongNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		want Outcome
	}{
		{strings.Repeat("Show.Name.", 48) + "S01E05.720p", OutcomeRead},
		{strings.Repeat("Show.Name.", 49) + "S01E", OutcomeNoReading},
		{"[Grp] " + strings.Repeat("Show Name ", 48) + "- 05 [1080p]", OutcomeRead},
		{"[Grp] " + strings.Repeat("Show Name ", 49) + "- 0", OutcomeNoReading},
	} {
		got := Read(t.Context(), SetSonarrV4, tc.name)
		if got.Outcome != tc.want {
			t.Errorf("%d bytes: outcome %v %v, want %v", len(tc.name), got.Outcome, got.Refusal, tc.want)
		}
	}
}

// TestMarkedMatchesInBudget is TestMarkedMatches with the production match
// timeout, run serially so no other shard competes for the CPU: a rule the
// slot groups slow past the timeout fails.
func TestMarkedMatchesInBudget(t *testing.T) {
	markedMatches(t, matchTimeout, 1)
}
