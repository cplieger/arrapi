// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// The budgets are the production build's, which a race build is too slow
// for; CI runs this file through the module's .go-test-tags.

//go:build episode_timing && !race

package episode

import "testing"

// TestReadLongNames reads maxLenNames on both sets with the production match
// timeout and set budget: none may run out of time.
func TestReadLongNames(t *testing.T) {
	for _, tc := range maxLenNames {
		for set, want := range map[Set]Outcome{SetSonarrV4: tc.v4, SetSonarrV5: tc.v5} {
			if got := Read(t.Context(), set, tc.name); got.Outcome != want {
				t.Errorf("%v %q: outcome %v %v, want %v", set, tc.name, got.Outcome, got.Refusal, want)
			}
			if key, err := TitleKey(t.Context(), set, tc.name); err != nil || key == "" {
				t.Errorf("%v %q: TitleKey %q, %v", set, tc.name, key, err)
			}
		}
	}
}

// TestMarkedMatchesInBudget is TestMarkedMatches with the production match
// timeout, run serially so no other shard competes for the CPU: a rule the
// slot groups slow past the timeout fails.
func TestMarkedMatchesInBudget(t *testing.T) {
	markedMatches(t, matchTimeout, 1)
}
