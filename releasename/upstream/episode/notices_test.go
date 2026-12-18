// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"os"
	"strings"
	"testing"
)

// TestThirdPartyNotices: the module root's notices carry releasename/upstream's
// sections verbatim, and each section ends with its upstream's licence text.
func TestThirdPartyNotices(t *testing.T) {
	sections := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, s, ok := strings.Cut(string(b), "\n## ")
		if !ok {
			t.Fatalf("%s has no section", path)
		}
		return "## " + s
	}
	upstream := sections("../THIRD_PARTY_NOTICES.md")
	if root := sections("../../../THIRD_PARTY_NOTICES.md"); root != upstream {
		t.Error("the root THIRD_PARTY_NOTICES.md sections differ from releasename/upstream's")
	}
	for name, file := range map[string]string{"Sonarr": "../LICENSE", "Diacritical.Net": "testdata/sonarr-v5/diacritical/LICENSE"} {
		_, s, ok := strings.Cut(upstream, "## "+name+"\n")
		if !ok {
			t.Errorf("no %s section", name)
			continue
		}
		s, _, _ = strings.Cut(s, "\n## ")
		license, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(s, "```text\n"+string(license)+"```\n") {
			t.Errorf("the %s section's licence text is not %s", name, file)
		}
	}
}
