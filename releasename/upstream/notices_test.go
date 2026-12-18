// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package upstream

import (
	"bufio"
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
	upstream := sections("THIRD_PARTY_NOTICES.md")
	if root := sections("../../THIRD_PARTY_NOTICES.md"); root != upstream+"\n"+sections("../internal/netregex/THIRD_PARTY_NOTICES.md") {
		t.Error("the root THIRD_PARTY_NOTICES.md sections are not releasename/upstream's, then netregex's")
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

// sidecars is the licence expression each testdata file's REUSE sidecar
// states, by its content's origin.
var sidecars = map[string]string{
	"upstream.json":           "GPL-3.0-or-later AND GPL-3.0-only AND MIT",
	"fixture_exceptions.json": "GPL-3.0-or-later AND GPL-3.0-only",
	"golden/fixtures.json":    "GPL-3.0-or-later AND GPL-3.0-only",
	"golden/labels.json":      "GPL-3.0-or-later AND GPL-3.0-only",
	"golden/names.json":       "GPL-3.0-or-later AND GPL-3.0-only",
	"trash-guides/LICENSE":    "MIT",
}

// TestTestdataSidecars: every testdata file has its <file>.license sidecar,
// stating the expression sidecars names for it.
func TestTestdataSidecars(t *testing.T) {
	seen := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".license") {
			return err
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, "testdata"+string(filepath.Separator)))
		want, ok := sidecars[name]
		if !ok {
			t.Errorf("%s: no expected sidecar expression", name)
			return nil
		}
		seen++
		if got := sidecarExpression(t, path+".license"); got != want {
			t.Errorf("%s.license states %q, want %q", name, got, want)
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

func sidecarExpression(t *testing.T, path string) string {
	f, err := os.Open(path)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if v, ok := strings.CutPrefix(sc.Text(), "SPDX-License-Identifier: "); ok {
			return v
		}
	}
	return ""
}
