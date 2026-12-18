// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors

package upstream

import (
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4/releasename"
)

func BenchmarkParse(b *testing.B) {
	names := goldenNames(b)
	tables()
	b.ReportAllocs()
	for b.Loop() {
		for _, n := range names {
			Parse(n, releasename.Episode)
			Parse(n, releasename.Movie)
		}
	}
}

// BenchmarkParseWorstCase runs names at MaxNameLen built to make the
// lookaround patterns scan to the end from every position.
func BenchmarkParseWorstCase(b *testing.B) {
	tables()
	for _, unit := range []string{"ma ", "a-", "www.", "[a ", "Special.", "-x"} {
		name := strings.Repeat(unit, releasename.MaxNameLen/len(unit)+1)[:releasename.MaxNameLen]
		b.Run(strings.TrimSpace(unit), func(b *testing.B) {
			for b.Loop() {
				Parse(name, releasename.Episode)
				Parse(name, releasename.Movie)
			}
		})
	}
}
