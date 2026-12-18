// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestThirdPartyNotices: the module root's notices carry this package's
// sections, then netregex's, verbatim and one blank line apart, and each of
// this package's sections ends with its upstream's licence text.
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
	upstream, netregex := sections("THIRD_PARTY_NOTICES.md"), sections("../internal/netregex/THIRD_PARTY_NOTICES.md")
	if root := sections("../../THIRD_PARTY_NOTICES.md"); root != upstream+"\n"+netregex {
		t.Error("the root THIRD_PARTY_NOTICES.md sections are not releasename/upstream's, then netregex's")
	}
	// goLicense is the sha256 of Go's LICENSE (go1.27.5, $GOROOT/LICENSE).
	const goLicense = "911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad"
	goSection, _, _ := strings.Cut(netregex, "\n## ")
	_, text, _ := strings.Cut(goSection, "```text\n")
	text, _, _ = strings.Cut(text, "```\n")
	if sum := sha256.Sum256([]byte(text)); !strings.HasPrefix(goSection, "## Go\n") || hex.EncodeToString(sum[:]) != goLicense {
		t.Errorf("netregex's notices do not open with a Go section holding Go's LICENSE (sha256 %x)", sum)
	}
	licences := map[string]string{
		"Sonarr":          "LICENSE",
		"Radarr":          "LICENSE",
		"TRaSH-Guides":    "testdata/trash-guides/LICENSE",
		"Diacritical.Net": "episode/testdata/sonarr-v5/diacritical/LICENSE",
	}
	for name, file := range licences {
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
	if n := strings.Count(upstream, "\n## ") + 1; n != len(licences) {
		t.Errorf("%d sections, %d with a licence text", n, len(licences))
	}
}

// gplHolders are the holders of a file holding Sonarr's and Radarr's content.
const gplHolders = "SPDX-FileCopyrightText: 2026 cplieger\nSPDX-FileCopyrightText: Sonarr contributors\nSPDX-FileCopyrightText: Radarr contributors\n"

// sidecars is each testdata file's REUSE sidecar, by its content's origin.
var sidecars = map[string]string{
	"upstream.json":           gplHolders + "SPDX-FileCopyrightText: 2021 TRaSH\nSPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only AND MIT\n",
	"fixture_exceptions.json": gplHolders + "SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only\n",
	"golden/fixtures.json":    gplHolders + "SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only\n",
	"golden/labels.json":      gplHolders + "SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only\n",
	"golden/names.json":       "SPDX-FileCopyrightText: 2026 cplieger\nSPDX-FileCopyrightText: Sonarr contributors\nSPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only\n",
	"trash-guides/LICENSE":    "SPDX-FileCopyrightText: 2021 TRaSH\nSPDX-License-Identifier: MIT\n",
}

// TestTestdataSidecars: every testdata file has its <file>.license sidecar,
// as sidecars states it.
func TestTestdataSidecars(t *testing.T) {
	seen := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".license") {
			return err
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, "testdata"+string(filepath.Separator)))
		want, ok := sidecars[name]
		if !ok {
			t.Errorf("%s: no expected sidecar", name)
			return nil
		}
		seen++
		if got, err := os.ReadFile(path + ".license"); err != nil || string(got) != want {
			t.Errorf("%s.license is %q (%v), want %q", name, got, err, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != len(sidecars) {
		t.Errorf("%d testdata files, %d expected", seen, len(sidecars))
	}
}
