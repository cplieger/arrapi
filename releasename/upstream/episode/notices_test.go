// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"os"
	"strings"
	"testing"
)

// TestThirdPartyNotices: the module root's notices carry releasename/upstream's
// Sonarr section verbatim, and that section's licence text is
// releasename/upstream/LICENSE.
func TestThirdPartyNotices(t *testing.T) {
	section := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, s, ok := strings.Cut(string(b), "\n## Sonarr\n")
		if !ok {
			t.Fatalf("%s has no Sonarr section", path)
		}
		s, _, _ = strings.Cut(s, "\n## ")
		return s
	}
	upstream := section("../THIRD_PARTY_NOTICES.md")
	if root := section("../../../THIRD_PARTY_NOTICES.md"); root != upstream {
		t.Error("the root THIRD_PARTY_NOTICES.md Sonarr section differs from releasename/upstream's")
	}
	license, err := os.ReadFile("../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(upstream, "```text\n"+string(license)+"```\n") {
		t.Error("the Sonarr section's licence text is not releasename/upstream/LICENSE")
	}
}
