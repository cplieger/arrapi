package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/forgeapi/v3/github/githubtest"
)

const (
	setCommit    = "2222222222222222222222222222222222222222"
	setDir       = "sonarr-v4"
	setID        = "set-" + setDir
	setParser    = "namespace Arr\n{\n    public static class Parser\n    {\n        public static int Read() { return 1; }\n    }\n}\n"
	setLicence   = "The set's licence text.\n"
	setParserAt  = "src/Parser/Parser.cs"
	setLicenceAt = "docs/LICENSE.md"
)

func setManifest(branch string) map[string]any {
	return map[string]any{
		"commit": setCommit, "repository": "https://github.com/" + fixtureRepo, "branch": branch,
		"files": map[string]any{
			"Parser.cs":  map[string]any{"path": setParserAt, "sha256": strings.Repeat("0", 64)},
			"LICENSE.md": map[string]any{"path": setLicenceAt, "sha256": strings.Repeat("0", 64)},
		},
	}
}

// withSet writes the set dir with manifest into m's root, with copies of the
// donor files it also has f serve at every commit, and returns the copies'
// directory.
func withSet(t *testing.T, m *refreshModule, dir string, manifest map[string]any) string {
	t.Helper()
	m.f.files[fixtureRepo+"/"+setParserAt] = setParser
	m.f.files[fixtureRepo+"/"+setLicenceAt] = setLicence
	b, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	copies := rootPath(m.root, setsDir+"/"+dir)
	for name, body := range map[string]string{"manifest.json": string(b), "Parser.cs": setParser, "LICENSE.md": setLicence} {
		writeTestFile(t, filepath.Join(copies, name), body)
	}
	return copies
}

func writeTestFile(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func refreshNotices(t *testing.T, m *refreshModule) (string, []string, []notice) {
	t.Helper()
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	return out, changes, notices
}

func noticeOf(t *testing.T, notices []notice, id string) notice {
	t.Helper()
	for _, n := range notices {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no notice %s in %v", id, ids(notices))
	return notice{}
}

func TestRefreshWatchesTheEpisodeSets(t *testing.T) {
	t.Run("copies equal to the head give no notice", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		if _, _, notices := refreshNotices(t, m); len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
	t.Run("CRLF line breaks at the head read as the LF copy", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.atHead[fixtureRepo+"/"+setParserAt] = strings.ReplaceAll(setParser, "\n", "\r\n")
		if _, _, notices := refreshNotices(t, m); len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
	t.Run("a donor changed at the head is the set's notice, and no pull request", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.atHead[fixtureRepo+"/"+setParserAt] = strings.Replace(setParser, "return 1;", "return 2;", 1)
		out, changes, notices := refreshNotices(t, m)
		if len(changes) != 0 || len(notices) != 1 {
			t.Fatalf("changes %v, notices %v", changes, ids(notices))
		}
		n := notices[0]
		if n.ID != setID || n.Upstream != "sonarr" || n.From != setCommit || n.To != fixtureHead || !slices.Equal(n.Labels, []string{labelCandidate}) {
			t.Errorf("got %+v", n)
		}
		if want := "The episode set sonarr-v4 differs from Sonarr main: regenerate it"; n.Title != want {
			t.Errorf("title %q, want %q", n.Title, want)
		}
		diff := "`" + setParserAt + "`:\n\n```diff\n-         public static int Read() { return 1; }\n+         public static int Read() { return 2; }\n```"
		if !strings.Contains(n.Body, "head: `"+setParserAt+"`.\n") || !strings.Contains(n.Body, diff) || strings.Contains(n.Body, setLicenceAt) {
			t.Errorf("body:\n%s\nwant the Parser.cs path and diff only:\n%s", n.Body, diff)
		}
		if _, err := os.Stat(filepath.Join(out, "title")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("title: %v, want no pull request", err)
		}
	})
	t.Run("a copy that is not the head's file is the set's notice", func(t *testing.T) {
		m := newRefreshModule(t)
		copies := withSet(t, m, setDir, setManifest("main"))
		writeTestFile(t, filepath.Join(copies, "LICENSE.md"), "An edited copy.\n")
		_, _, notices := refreshNotices(t, m)
		if n := noticeOf(t, notices, setID); !strings.Contains(n.Body, "```diff\n- An edited copy.\n+ The set's licence text.\n```") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
	t.Run("a head at the set's commit names no compare window", func(t *testing.T) {
		m := newRefreshModule(t)
		copies := withSet(t, m, setDir, setManifest("main"))
		writeTestFile(t, filepath.Join(copies, "LICENSE.md"), "An edited copy.\n")
		m.f.branches[fixtureRepo+"@main"] = setCommit
		_, _, notices := refreshNotices(t, m)
		if n := noticeOf(t, notices, setID); n.Upstream != "sonarr" || n.From != "" || n.To != "" {
			t.Errorf("got %+v", n)
		}
	})
	t.Run("upstream text in a donor stays code", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.atHead[fixtureRepo+"/"+setParserAt] = strings.Replace(setParser, "return 1;", "return 1; // "+hostile, 1)
		_, _, notices := refreshNotices(t, m)
		if n := noticeOf(t, notices, setID); strings.Contains(n.Body, "<!--") || !strings.Contains(n.Body, "\n+         public static int Read() { return 1; // @user #12") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
	t.Run("a donor gone at the head", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.atHead[fixtureRepo+"/"+setParserAt] = ""
		_, _, notices := refreshNotices(t, m)
		if n := noticeOf(t, notices, setID); !strings.Contains(n.Body, "`"+setParserAt+"`: gone at `3333333`, removed or moved.") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
	t.Run("a gone branch is the set's notice, with no compare window", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.branches[fixtureRepo+"@main"] = ""
		_, _, notices := refreshNotices(t, m)
		n := noticeOf(t, notices, setID)
		if n.Upstream != "sonarr" || n.From != "" || n.To != "" {
			t.Errorf("got %+v", n)
		}
		if want := "Sonarr has no branch main, the line the episode set sonarr-v4 tracks"; n.Title != want {
			t.Errorf("title %q, want %q", n.Title, want)
		}
		if !strings.Contains(n.Body, "The set stays at `2222222`.") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
	t.Run("each set reads its own branch", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		const other = "4444444444444444444444444444444444444444"
		m.f.branches[fixtureRepo+"@main"] = other
		m.f.atHead[fixtureRepo+"/"+setParserAt] = "changed at the patterns' head only\n"
		_, _, notices := refreshNotices(t, m)
		if len(notices) != 0 {
			t.Errorf("notices %v: the set read the patterns' branch", ids(notices))
		}
	})
}

func TestRefreshProposesTheCommitsBesideASetNotice(t *testing.T) {
	m := newRefreshModule(t)
	withSet(t, m, setDir, setManifest("main"))
	m.f.atHead[fixtureRepo+"/"+setParserAt] = strings.Replace(setParser, "return 1;", "return 2;", 1)
	m.f.atHead[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "    }\n}\n", "        public static void Reset() { }\n    }\n}\n", 1)
	out, changes, notices := refreshNotices(t, m)
	if !slices.Equal(changes, []string{generated}) {
		t.Fatalf("changes %v", changes)
	}
	t.Run("the set notice comes first", func(t *testing.T) {
		if got := ids(notices); !slices.Equal(got, []string{setID, "sonarr-logic-qualityparser-cs"}) {
			t.Errorf("notices %v", got)
		}
	})
	t.Run("the body says which notices the merge closes", func(t *testing.T) {
		body := readText(t, filepath.Join(out, "body.md"))
		for _, want := range []string{
			"\n1 notice lists an upstream change outside the import, as a `community-data` issue. Merging records the commits above, which closes that issue, so review it first.\n",
			"\n1 notice names an episode set to update. Merging this does not close it: updating the set does.\n",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("body:\n%s\nwant %q", body, want)
			}
		}
	})
}

func TestRefreshRefusesASet(t *testing.T) {
	for _, c := range []struct {
		name string
		dir  string
		edit func(map[string]any)
		want string
	}{
		{"a directory name outside the id form", "Sonarr_V4", func(map[string]any) {}, "episode set Sonarr_V4: a set's directory name is of [a-z0-9-]"},
		{"no branch", setDir, func(s map[string]any) { delete(s, "branch") }, "names no branch, the line the set tracks"},
		{"a branch the API path cannot hold", setDir, func(s map[string]any) { s["branch"] = "../main" }, `branch "../main"`},
		{"a repository no upstream names", setDir, func(s map[string]any) { s["repository"] = "https://github.com/Other/Repo" }, `repository "https://github.com/Other/Repo" is no upstream of patterns.manifest.json`},
		{"a short commit", setDir, func(s map[string]any) { s["commit"] = "2222222" }, `commit "2222222" is not a 40-hex commit`},
		{"an unknown key", setDir, func(s map[string]any) { s["pinned"] = true }, `json: unknown field "pinned"`},
		{"no donor file", setDir, func(s map[string]any) { s["files"] = map[string]any{} }, "lists no donor file"},
		{"a path that is not clean", setDir, func(s map[string]any) {
			s["files"] = map[string]any{"Parser.cs": map[string]any{"path": "src/../Parser.cs", "sha256": ""}}
		}, `Parser.cs: path "src/../Parser.cs" is not a clean slash path`},
		{"a path naming another file", setDir, func(s map[string]any) {
			s["files"] = map[string]any{"Parser.cs": map[string]any{"path": "src/Parser/Other.cs", "sha256": ""}}
		}, `Parser.cs: path "src/Parser/Other.cs" names another file`},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newRefreshModule(t)
			s := setManifest("main")
			c.edit(s)
			withSet(t, m, c.dir, s)
			checkRefused(t, m, c.want)
		})
	}
	t.Run("a set directory with no manifest", func(t *testing.T) {
		m := newRefreshModule(t)
		writeTestFile(t, rootPath(m.root, setsDir+"/"+setDir+"/Parser.cs"), setParser)
		checkRefused(t, m, "episode set "+setDir+": open ")
	})
	t.Run("a head that is not a commit", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.branches[fixtureRepo+"@main"] = "<html>"
		checkRefused(t, m, "episode set "+setDir+": "+fixtureRepo+" main head: ResolveRef: answer_mismatch")
	})
	t.Run("a donor read that fails", func(t *testing.T) {
		m := newRefreshModule(t)
		withSet(t, m, setDir, setManifest("main"))
		m.f.statuses[fixtureRepo+"/"+setParserAt] = 500
		checkRefused(t, m, "episode set "+setDir+": fetch ")
	})
}

// checkRefused wants the refresh to fail with want and write nothing.
func checkRefused(t *testing.T, m *refreshModule, want string) {
	t.Helper()
	out, err := m.refresh(t, "")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("out: %v, want nothing written", err)
	}
}

// TestEpisodeSetsAreTheRepos reads the checkout's sets: each tracks a
// Sonarr line, and v5 watches the project file that pins Diacritical.Net.
func TestEpisodeSetsAreTheRepos(t *testing.T) {
	m, err := loadManifest(rootPath(repoRoot, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	sets, err := readSets(repoRoot, m)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range sets {
		got[s.dir] = s.upstream + " " + s.Branch
	}
	if want := map[string]string{"sonarr-v4": "sonarr main", "sonarr-v5": "sonarr develop"}; !maps.Equal(got, want) {
		t.Fatalf("sets %v, want %v", got, want)
	}
	t.Run("v5 watches Sonarr.Common.csproj", func(t *testing.T) {
		for _, s := range sets {
			if f := s.Files["Sonarr.Common.csproj"]; s.dir == "sonarr-v5" && f.Path != "src/NzbDrone.Common/Sonarr.Common.csproj" {
				t.Errorf("v5 lists %+v", f)
			}
		}
	})
	t.Run("ci accepts each set's notices", func(t *testing.T) {
		for i := range sets {
			s := &sets[i]
			sections := []string{codeSpan("src/a.cs") + ":\n\n" + diffBlock([]string{"- @x #12", "+ https://e.example"}, maxDiffLines)}
			checkCIAccepts(t, []notice{changedNotice(s, []string{codeSpan("src/a.cs")}, sections, commitH)})
			checkCIAccepts(t, []notice{goneBranchNotice(s)})
		}
	})
}

func TestNoticesPutTheSetsFirst(t *testing.T) {
	u := newWatchUpstream()
	for i := range maxNotices + 2 {
		u.atHead(trashRepo, sonarrCF+fmt.Sprintf("/new-%02d.json", i), cfJSON(fmt.Sprintf("n%d", i), "x", 1))
	}
	set := notice{ID: setID, Title: "set", Body: "b", Labels: []string{labelCandidate}}
	v5 := notice{ID: "set-sonarr-v5", Title: "set", Body: "b", Labels: []string{labelCandidate}}
	got, err := noticesAfter(t, u, watchManifest(radarrCF), []notice{set, v5})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 50 || got[0].ID != setID || got[1].ID != v5.ID || got[49].ID != "more" {
		t.Fatalf("got %d notices: %v", len(got), ids(got))
	}
	if want := "5 more upstream changes outside the imported patterns"; got[49].Title != want {
		t.Errorf("last %q, want %q", got[49].Title, want)
	}
	t.Run("a set notice keeps its id from every other notice", func(t *testing.T) {
		set.ID = "trash-guides-cf-new-00"
		if _, err := noticesAfter(t, u, watchManifest(radarrCF), []notice{set}); err == nil || !strings.Contains(err.Error(), "share the id trash-guides-cf-new-00") {
			t.Errorf("got %v", err)
		}
	})
}

func TestProposeCountsOnlyTheNoticesAMergeRetires(t *testing.T) {
	const share = "release-patterns: 1 of 1 shared"
	m := &manifest{Upstreams: map[string]upstreamDecl{"sonarr": {Repo: fixtureRepo, Branch: "develop"}}}
	from, to := map[string]string{"sonarr": fixtureRecorded}, map[string]string{"sonarr": fixtureHead}
	set := notice{ID: setID, regenerate: true}
	t.Run("set notices alone propose no commit-only change", func(t *testing.T) {
		p := propose(m, from, to, share, []changedFile{{name: generated, data: []byte("x")}}, []notice{set, set})
		if len(p.changes) != 0 || p.title != "" || len(p.notices) != 2 {
			t.Errorf("proposed %q %v with %d notices", p.title, p.changes, len(p.notices))
		}
	})
	t.Run("a moved import counts the set notices apart", func(t *testing.T) {
		p := propose(m, from, to, share, []changedFile{{name: generated, data: []byte("x"), moved: true}}, []notice{set, set})
		if want := "\n2 notices name episode sets to update. Merging this does not close them: updating the sets does.\n"; !strings.HasSuffix(p.body, want) {
			t.Errorf("body:\n%s\nwant it to end with:\n%s", p.body, want)
		}
		if strings.Contains(p.body, "outside the import") {
			t.Errorf("body counts a set notice as one the merge closes:\n%s", p.body)
		}
	})
}

func TestHeadResolvesOncePerRun(t *testing.T) {
	gh := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {
		{sha: commitH, branches: []string{"develop"}},
		{sha: recordedP, branches: []string{"main"}},
	}})
	up := newUpstream("http://raw.invalid", clientOn(t, gh, ""))
	first, err := up.head(t.Context(), sonarrRp, "develop")
	if err != nil || first != commitH {
		t.Fatalf("first read %s, %v; want %s", first, err, commitH)
	}
	gh.Commits.Add(sonarrRp, &githubtest.Commit{SHA: setCommit, Branches: []string{"develop"}})
	sent := len(gh.Requests())
	again, err := up.head(t.Context(), sonarrRp, "develop")
	if err != nil || again != first || len(gh.Requests()) != sent {
		t.Errorf("second read after a push %s, %v, %d requests; want %s and none", again, err, len(gh.Requests())-sent, first)
	}
	if other, err := up.head(t.Context(), sonarrRp, "main"); err != nil || other != recordedP {
		t.Errorf("another branch %s, %v; want %s", other, err, recordedP)
	}
}

// TestHeadReadsOnlyABranch: a tag spelled like the branch is no head, so a
// line whose branch is gone reads as gone.
func TestHeadReadsOnlyABranch(t *testing.T) {
	gh := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {{sha: recordedP, branches: []string{"main"}}}})
	gh.Releases.AddTag(sonarrRp, githubtest.Tag{Name: "develop", Commit: recordedP})
	up := newUpstream("http://raw.invalid", clientOn(t, gh, ""))
	if head, err := up.head(t.Context(), sonarrRp, "develop"); !errors.Is(err, errNotFound) {
		t.Errorf("got %s, %v; want not found", head, err)
	}
}
