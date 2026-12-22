package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/cplieger/forgeapi/v3/github/githubtest"
)

const (
	recordedP = "1111111111111111111111111111111111111111"
	commitH   = "3333333333333333333333333333333333333333"
	sonarrRp  = "Sonarr/Sonarr"
	radarrRp  = "Radarr/Radarr"
	sonarrCF  = "docs/json/sonarr/cf"
	radarrCF  = "docs/json/radarr/cf"
)

const watchParser = `using System.Text.RegularExpressions;
namespace Arr
{
    public static class QualityParser
    {
        // the source table
        private static readonly Regex SourceRegex = new(@"\b(?:(?<stream>STREAM[-_. ]X))\b",
            RegexOptions.Compiled | RegexOptions.IgnoreCase);

        public static string Parse(string name)
        {
            return name.Trim();
        }
    }
}
`

const watchEnum = `namespace Arr
{
    public enum QualitySource
    {
        Unknown,
        Online
    }
}
`

func watchManifest() map[string]any {
	enum := func(upstream, kind string) map[string]any {
		return map[string]any{
			"id": "source-enum/" + kind, "upstream": upstream, "path": enumPath, "owner": "Arr", "symbol": "QualitySource",
			"kind": "enum", "members": map[string][]string{"Unknown": {"SourceUnknown"}, "Online": {"Stream"}},
		}
	}
	cf := func(dir, stem string) map[string]any {
		return map[string]any{"path": dir + "/" + stem + ".json", "trash_id": stem + "-id", "specs": []string{"Name"}}
	}
	return map[string]any{
		"version": 1,
		"upstreams": map[string]any{
			"trash-guides": fixtureUpstream(trashRepo, "master"),
			"sonarr":       fixtureUpstream(sonarrRp, "develop"),
			"radarr":       fixtureUpstream(radarrRp, "develop"),
		},
		"symbols": []any{
			map[string]any{
				"id": "source/episode", "upstream": "sonarr", "path": parserPath, "owner": "Arr.QualityParser", "symbol": "SourceRegex",
				"kind": "regex", "options": []string{"IgnoreCase"}, "groups": map[string]string{"stream": "Stream"},
			},
			enum("sonarr", "episode"), enum("radarr", "movie"),
		},
		"custom_formats": []any{
			map[string]any{"id": "streaming/amzn", "label": "AMZN", "files": map[string]any{
				"sonarr": cf(sonarrCF, "amzn"), "radarr": cf(radarrCF, "amzn"),
			}},
			map[string]any{"id": "streaming/funi", "label": "FUNI", "files": map[string]any{
				"sonarr": cf(sonarrCF, "funi"),
			}},
		},
		"watch": map[string]any{"classes": []any{
			map[string]any{"key": "audio", "title": "audio", "reason": "arrapi reads no audio facts.", "stems": []string{"dts*", "aac"}},
		}},
	}
}

// cfJSON is a CF file with one ReleaseTitleSpecification.
func cfJSON(id, value string, score int) string {
	b, _ := json.Marshal(map[string]any{
		"trash_id": id, "trash_scores": map[string]int{"default": score}, "name": strings.ToUpper(id),
		"specifications": []any{map[string]any{
			"name": "Name", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true,
			"fields": map[string]any{"value": value},
		}},
	})
	return string(b)
}

// watchUpstream is a fake GitHub over commits P and H.
type watchUpstream struct {
	mu    sync.Mutex
	heads map[string]string // repo -> head
	files map[string]string // repo@ref/path -> body
}

func newWatchUpstream() *watchUpstream {
	u := &watchUpstream{
		heads: map[string]string{trashRepo: commitH, sonarrRp: commitH, radarrRp: commitH},
		files: map[string]string{},
	}
	for _, ref := range []string{recordedP, commitH} {
		for _, repo := range []string{sonarrRp, radarrRp} {
			u.put(repo, ref, enumPath, watchEnum)
		}
		u.put(sonarrRp, ref, parserPath, watchParser)
		u.put(trashRepo, ref, sonarrCF+"/amzn.json", cfJSON("amzn-id", `\bamzn\b`, 1))
		u.put(trashRepo, ref, radarrCF+"/amzn.json", cfJSON("amzn-id", `\bamzn\b`, 1))
		u.put(trashRepo, ref, sonarrCF+"/funi.json", cfJSON("funi-id", `\bfuni\b`, 1))
		u.put(trashRepo, ref, sonarrCF+"/hfr.json", cfJSON("hfr-id", `\bHFR\b`, 1))
		u.put(trashRepo, ref, radarrCF+"/hfr.json", cfJSON("hfr-id", `\bHFR\b`, 1))
		u.put(trashRepo, ref, sonarrCF+"/dts-x.json", cfJSON("dtsx-id", `\bDTS-X\b`, 1))
		u.put(trashRepo, ref, sonarrCF+"/aac.json", cfJSON("aac-id", `\bAAC\b`, 1))
	}
	return u
}

func (u *watchUpstream) put(repo, ref, p, body string) { u.files[repo+"@"+ref+"/"+p] = body }

// atHead sets a file at H, or deletes it for an empty body.
func (u *watchUpstream) atHead(repo, p, body string) {
	if body == "" {
		delete(u.files, repo+"@"+commitH+"/"+p)
		return
	}
	u.put(repo, commitH, p, body)
}

// serve is the raw host, answering /raw/<owner>/<name>/<ref>/<path>.
func (u *watchUpstream) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/raw/"), "/", 4)
		if len(parts) < 4 {
			http.NotFound(w, r)
			return
		}
		body, ok := u.files[parts[0]+"/"+parts[1]+"@"+parts[2]+"/"+parts[3]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// github is a fake GitHub holding u's commits P and H and each repository's
// head, every one of fakeBranches at the head; a head of "" has no branch.
func (u *watchUpstream) github(t *testing.T) *githubtest.Fake {
	t.Helper()
	commits := map[string][]fakeCommit{}
	for repo, head := range u.heads {
		shas := map[string]bool{recordedP: true, commitH: true}
		if head != "" {
			shas[head] = true
		}
		for _, sha := range slices.Sorted(maps.Keys(shas)) {
			c := fakeCommit{sha: sha, files: map[string]string{}}
			if sha == head {
				c.branches = fakeBranches
			}
			for key, body := range u.files {
				if p, ok := strings.CutPrefix(key, repo+"@"+sha+"/"); ok {
					c.files[p] = body
				}
			}
			commits[repo] = append(commits[repo], c)
		}
	}
	return fakeGitHub(t, commits)
}

// runNotices returns the notices from P, recorded for every upstream, to
// the heads u names.
func runNotices(t *testing.T, u *watchUpstream) []notice {
	t.Helper()
	got, err := tryNotices(t, u, watchManifest())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func tryNotices(t *testing.T, u *watchUpstream, manifest map[string]any) ([]notice, error) {
	t.Helper()
	return noticesAfter(t, u, manifest, nil)
}

// noticesAfter returns the notices from P, recorded for every upstream, to
// the heads u names, after the episode set notices sets.
func noticesAfter(t *testing.T, u *watchUpstream, manifest map[string]any, sets []notice) ([]notice, error) {
	t.Helper()
	name := rootPath(t.TempDir(), manifestFile)
	b, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, b, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := loadManifest(name)
	if err != nil {
		return nil, err
	}
	srv := u.serve(t)
	up := newUpstream(srv.URL+"/raw", clientOn(t, u.github(t), ""))
	from := map[string]string{}
	for name := range m.Upstreams {
		from[name] = recordedP
	}
	to, err := heads(t.Context(), m, up)
	if err != nil {
		return nil, err
	}
	w, err := newWatcher(m, up, from, to)
	if err != nil {
		return nil, err
	}
	got, err := w.notices(t.Context(), sets)
	if err == nil {
		checkCIAccepts(t, got)
	}
	return got, err
}

func ids(notices []notice) []string {
	out := make([]string, len(notices))
	for i := range notices {
		out[i] = notices[i].ID
	}
	return out
}

func TestNoticesNothingWithoutAChange(t *testing.T) {
	t.Run("heads at the recorded commits", func(t *testing.T) {
		u := newWatchUpstream()
		for repo := range u.heads {
			u.heads[repo] = recordedP
		}
		if got := runNotices(t, u); len(got) != 0 {
			t.Errorf("got %v", ids(got))
		}
	})
	t.Run("heads moved, files the same", func(t *testing.T) {
		if got := runNotices(t, newWatchUpstream()); len(got) != 0 {
			t.Errorf("got %v", ids(got))
		}
	})
}

func TestNoticeCandidateChange(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, radarrCF+"/hfr.json", cfJSON("hfr-id", `\b(HFR|HighFrameRate)\b`, 1))
	got := runNotices(t, u)
	if want := []string{"trash-guides-cf-hfr"}; !slices.Equal(ids(got), want) {
		t.Fatalf("got %v, want %v", ids(got), want)
	}
	n := got[0]
	t.Run("title and labels", func(t *testing.T) {
		if n.Title != "TRaSH custom format hfr changed (not imported)" || !slices.Equal(n.Labels, []string{"candidate"}) {
			t.Errorf("got %q %v", n.Title, n.Labels)
		}
	})
	t.Run("the window is the recorded commit to the head", func(t *testing.T) {
		if n.Upstream != "trash-guides" || n.From != recordedP || n.To != commitH {
			t.Errorf("got %s %s..%s", n.Upstream, n.From, n.To)
		}
	})
	t.Run("body names the spec change and the radarr file only", func(t *testing.T) {
		want := "- `Name` (`ReleaseTitleSpecification`, required): value changed from `\\bHFR\\b` to `\\b(HFR|HighFrameRate)\\b`."
		if !strings.Contains(n.Body, want) || !strings.Contains(n.Body, "**Radarr**") || strings.Contains(n.Body, "**Sonarr**") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
}

func TestNoticeRootLevelFormat(t *testing.T) {
	m := watchManifest()
	amzn := m["custom_formats"].([]any)[0].(map[string]any)["files"].(map[string]any)
	amzn["radarr"] = map[string]any{"path": "amzn.json", "trash_id": "amzn-id", "specs": []string{"Name"}}
	u := newWatchUpstream()
	for _, ref := range []string{recordedP, commitH} {
		u.put(trashRepo, ref, "amzn.json", cfJSON("amzn-id", `\bamzn\b`, 1))
		u.put(trashRepo, ref, "hfr.json", cfJSON("hfr-id", `\bHFR\b`, 1))
	}
	u.atHead(trashRepo, "hfr.json", cfJSON("hfr-id", `\b(HFR|HighFrameRate)\b`, 1))
	got, err := tryNotices(t, u, m)
	if err != nil || !slices.Equal(ids(got), []string{"trash-guides-cf-hfr"}) {
		t.Fatalf("got %v, %v; want trash-guides-cf-hfr", ids(got), err)
	}
	want := "**Radarr**, `hfr.json`:\n\n- `Name` (`ReleaseTitleSpecification`, required): value changed from `\\bHFR\\b` to `\\b(HFR|HighFrameRate)\\b`."
	if !strings.Contains(got[0].Body, want) {
		t.Errorf("body:\n%s", got[0].Body)
	}
}

func TestNoticeQuotesASpecNameWhole(t *testing.T) {
	u := newWatchUpstream()
	cf := strings.Replace(cfJSON("hfr-id", `\bHFR\b`, 1), `"name":"Name"`, `"name":"Name\u0000[x](https://example.com) @someone"`, 1)
	u.atHead(trashRepo, radarrCF+"/hfr.json", cf)
	got := runNotices(t, u)
	if len(got) != 1 {
		t.Fatalf("got %v", ids(got))
	}
	want := "- `Name [x](https://example.com) @someone` (`ReleaseTitleSpecification`, required): added, value `\\bHFR\\b`."
	if !strings.Contains(got[0].Body, want) || strings.Contains(got[0].Body, "occurrence") {
		t.Errorf("body:\n%s", got[0].Body)
	}
}

func TestNoticesIgnoreScoresAndImportedFormats(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, sonarrCF+"/hfr.json", cfJSON("hfr-id", `\bHFR\b`, 900))
	u.atHead(trashRepo, sonarrCF+"/amzn.json", cfJSON("amzn-id", `\bamazon\b`, 1))
	if got := runNotices(t, u); len(got) != 0 {
		t.Errorf("got %v", ids(got))
	}
}

func TestNoticeNewFileUnderAnImportedStem(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, radarrCF+"/funi.json", cfJSON("funi-r-id", `\bfuni\b`, 1))
	u.atHead(trashRepo, sonarrCF+"/funi.json", cfJSON("funi-id", `\bfunimation\b`, 1))
	got := runNotices(t, u)
	if want := []string{"trash-guides-new-funi"}; !slices.Equal(ids(got), want) {
		t.Fatalf("got %v, want %v", ids(got), want)
	}
	t.Run("lists the new file", func(t *testing.T) {
		if !strings.Contains(got[0].Body, "- New file.\n- `Name` (`ReleaseTitleSpecification`, required): added, value `\\bfuni\\b`.") {
			t.Errorf("body:\n%s", got[0].Body)
		}
	})
	t.Run("leaves out the imported file's change", func(t *testing.T) {
		if strings.Contains(got[0].Body, "**Sonarr**") {
			t.Errorf("body:\n%s", got[0].Body)
		}
	})
}

func TestNoticeClassDigest(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, sonarrCF+"/dts-x.json", cfJSON("dtsx-id", `\bDTS[-.]?X\b`, 1))
	u.atHead(trashRepo, sonarrCF+"/aac.json", "")
	got := runNotices(t, u)
	if want := []string{"trash-guides-class-audio"}; !slices.Equal(ids(got), want) {
		t.Fatalf("got %v, want %v", ids(got), want)
	}
	n := got[0]
	t.Run("one notice lists both stems", func(t *testing.T) {
		if !strings.Contains(n.Body, "aac.json") || !strings.Contains(n.Body, "- Removed.") || !strings.Contains(n.Body, "dts-x.json") {
			t.Errorf("body:\n%s", n.Body)
		}
	})
	t.Run("labelled out of model", func(t *testing.T) {
		if n.Title != "TRaSH audio formats changed (digest)" || !slices.Equal(n.Labels, []string{"out-of-model"}) {
			t.Errorf("got %q %v", n.Title, n.Labels)
		}
	})
}

func TestNoticeRenameIsOneMove(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, sonarrCF+"/hfr.json", "")
	u.atHead(trashRepo, sonarrCF+"/high-frame-rate.json", cfJSON("hfr-id", `\bHFR\b`, 1))
	got := runNotices(t, u)
	if want := []string{"trash-guides-cf-high-frame-rate"}; !slices.Equal(ids(got), want) {
		t.Fatalf("got %v, want %v", ids(got), want)
	}
	if !strings.Contains(got[0].Body, "- Moved from ") || strings.Contains(got[0].Body, "added") {
		t.Errorf("body:\n%s", got[0].Body)
	}
}

func TestNoticeMoveReadsTheTrashIDExactly(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, sonarrCF+"/hfr.json", "")
	cf := strings.Replace(cfJSON("hfr-id", `\bHFR\b`, 1), `"trash_id":"hfr-id"`, `"trash_id":"hfr-id","Trash_Id":"hfr-id"`, 1)
	u.atHead(trashRepo, sonarrCF+"/high-frame-rate.json", cf)
	got := runNotices(t, u)
	unreadable := false
	for _, n := range got {
		if strings.Contains(n.Body, "- Moved from ") {
			t.Errorf("a trash_id in two spellings read as a move:\n%s", n.Body)
		}
		unreadable = unreadable || strings.Contains(n.Body, "The file is not a readable custom format: `keys \"trash_id\" and \"Trash_Id\" differ only in case`.")
	}
	if !unreadable {
		t.Errorf("no notice reads the new file as unreadable: %v", ids(got))
	}
}

func TestNoticeLogicOutsideImportedSymbols(t *testing.T) {
	t.Run("an imported pattern, a comment and indentation change nothing", func(t *testing.T) {
		u := newWatchUpstream()
		src := strings.Replace(watchParser, `(?<stream>STREAM[-_. ]X)`, `(?<stream>STREAM[-_. ]?X)`, 1)
		src = strings.Replace(src, "// the source table", "// the sources", 1)
		src = strings.Replace(src, "            return name.Trim();", "                return  name.Trim();", 1)
		u.atHead(sonarrRp, parserPath, src)
		if got := runNotices(t, u); len(got) != 0 {
			t.Errorf("got %v", ids(got))
		}
	})
	for _, c := range []struct{ name, before, after string }{
		{"whitespace in a string literal is a change", `return name.Trim() + " x";`, `return name.Trim() + "  x";`},
		{"whitespace in a character literal is a change", "return name.Trim('\t');", "return name.Trim(' ');"},
		{"whitespace in a string in an interpolation hole is a change", `return $"{string.Join(" ", name)}";`, `return $"{string.Join("  ", name)}";`},
		{"whitespace in a multi-line verbatim string is a change", "return @\"a\n b\";", "return @\"a\n  b\";"},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newWatchUpstream()
			u.put(sonarrRp, recordedP, parserPath, strings.Replace(watchParser, "return name.Trim();", c.before, 1))
			u.atHead(sonarrRp, parserPath, strings.Replace(watchParser, "return name.Trim();", c.after, 1))
			if got := runNotices(t, u); !slices.Equal(ids(got), []string{"sonarr-logic-qualityparser-cs"}) {
				t.Errorf("got %v", ids(got))
			}
		})
	}
	t.Run("code outside them is a candidate", func(t *testing.T) {
		u := newWatchUpstream()
		u.atHead(sonarrRp, parserPath, strings.Replace(watchParser, "return name.Trim();", "return name.Trim().ToLower();", 1))
		got := runNotices(t, u)
		if want := []string{"sonarr-logic-qualityparser-cs"}; !slices.Equal(ids(got), want) {
			t.Fatalf("got %v, want %v", ids(got), want)
		}
		n := got[0]
		if !strings.Contains(n.Body, "```diff\n- return name.Trim();\n+ return name.Trim().ToLower();\n```") {
			t.Errorf("body:\n%s", n.Body)
		}
		if n.Title != "Sonarr QualityParser.cs logic changed outside the imported patterns" || !slices.Equal(n.Labels, []string{"candidate"}) || n.Upstream != "sonarr" {
			t.Errorf("got %q %v %s", n.Title, n.Labels, n.Upstream)
		}
	})
	for _, eol := range []struct{ name, text string }{{"CR", "\r"}, {"U+2028", "\u2028"}} {
		t.Run("a file with "+eol.name+" line ends shows the changed line", func(t *testing.T) {
			u := newWatchUpstream()
			src := strings.ReplaceAll(watchParser, "\n", eol.text)
			u.put(sonarrRp, recordedP, parserPath, src)
			u.atHead(sonarrRp, parserPath, strings.Replace(src, "return name.Trim();", "return name.Trim().ToLower();", 1))
			got := runNotices(t, u)
			if len(got) != 1 || !strings.Contains(got[0].Body, "```diff\n- return name.Trim();\n+ return name.Trim().ToLower();\n```") {
				t.Errorf("got %v", got)
			}
		})
	}
	t.Run("a directive edit inside an imported declaration is a change", func(t *testing.T) {
		u := newWatchUpstream()
		withLine := func(n string) string {
			return strings.Replace(watchParser, "\n            RegexOptions.Compiled", "\n#line "+n+"\n            RegexOptions.Compiled", 1)
		}
		u.put(sonarrRp, recordedP, parserPath, withLine("5"))
		u.atHead(sonarrRp, parserPath, withLine("6"))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "- #line 5\n+ #line 6") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("a line added to an imported multi-line pattern changes nothing", func(t *testing.T) {
		u := newWatchUpstream()
		two := strings.Replace(watchParser, `(?<stream>STREAM[-_. ]X)`, "(?<stream>STREAM[-_. ]X)\n            ", 1)
		u.put(sonarrRp, recordedP, parserPath, two)
		u.atHead(sonarrRp, parserPath, strings.Replace(two, "\n            ", "\n            \n            ", 1))
		if got := runNotices(t, u); len(got) != 0 {
			t.Errorf("got %v", ids(got))
		}
	})
	t.Run("a sibling variable of an imported declaration stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		src := strings.Replace(watchParser, "RegexOptions.IgnoreCase);", "RegexOptions.IgnoreCase), HelperRegex = new(@\"a\");", 1)
		u.put(sonarrRp, recordedP, parserPath, src)
		u.atHead(sonarrRp, parserPath, strings.Replace(src, `new(@"a")`, `new(@"b")`, 1))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, `HelperRegex = new(@"b");`) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("an uninitialized sibling of an imported declaration stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		src := strings.Replace(watchParser, "RegexOptions.IgnoreCase);", "RegexOptions.IgnoreCase), HelperRegex;", 1)
		u.put(sonarrRp, recordedP, parserPath, src)
		u.atHead(sonarrRp, parserPath, strings.Replace(src, "HelperRegex;", "OtherRegex;", 1))
		if got := runNotices(t, u); len(got) != 1 {
			t.Errorf("got %v", ids(got))
		}
	})
	t.Run("an imported declaration with no terminator stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		src := strings.Replace(watchParser, "RegexOptions.IgnoreCase);", "RegexOptions.IgnoreCase)", 1)
		u.put(sonarrRp, recordedP, parserPath, src)
		u.atHead(sonarrRp, parserPath, strings.Replace(src, "RegexOptions.Compiled | RegexOptions.IgnoreCase)", "RegexOptions.IgnoreCase)", 1))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "+ RegexOptions.IgnoreCase)") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("an imported declaration the importer refuses stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		joined := func(s string) string {
			return strings.Replace(watchParser, `X))\b",`, `X))\b" + "`+s+`",`, 1)
		}
		u.put(sonarrRp, recordedP, parserPath, joined("a"))
		u.atHead(sonarrRp, parserPath, joined("b"))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, `+ private static readonly Regex SourceRegex = new(@"\b(?:(?<stream>STREAM[-_. ]X))\b" + "b",`) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("an enum's optional semicolon changes nothing", func(t *testing.T) {
		u := newWatchUpstream()
		u.atHead(sonarrRp, enumPath, strings.Replace(watchEnum, "        Online\n    }\n", "        Online\n    };\n", 1))
		if got := runNotices(t, u); len(got) != 0 {
			t.Errorf("got %v", ids(got))
		}
	})
	t.Run("a file with a conditional directive is compared by its bytes", func(t *testing.T) {
		u := newWatchUpstream()
		src := strings.Replace(watchParser, "        public static string Parse", "#if DEBUG\n        public static void Log() { }\n#endif\n        public static string Parse", 1)
		u.put(sonarrRp, recordedP, parserPath, src)
		u.atHead(sonarrRp, parserPath, strings.Replace(src, "// the source table", "// the sources", 1))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "The watch could not read the file's code, so it compared its bytes: `line 10: conditional compilation is not read`.") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("a removed file is reported", func(t *testing.T) {
		u := newWatchUpstream()
		u.atHead(sonarrRp, parserPath, "")
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "The file is gone at ") {
			t.Errorf("got %v", ids(got))
		}
	})
}

func TestNoticesCapAtCIsLimit(t *testing.T) {
	u := newWatchUpstream()
	for i := range maxNotices + 2 {
		u.atHead(trashRepo, sonarrCF+fmt.Sprintf("/new-%02d.json", i), cfJSON(fmt.Sprintf("n%d", i), "x", 1))
	}
	got := runNotices(t, u)
	if len(got) != maxNotices {
		t.Fatalf("%d notices, want %d", len(got), maxNotices)
	}
	more := got[maxNotices-1]
	t.Run("the last lists the three left over", func(t *testing.T) {
		want := "- `TRaSH custom format new-49 changed (not imported)`\n- `TRaSH custom format new-50 changed (not imported)`\n- `TRaSH custom format new-51 changed (not imported)`\n"
		if more.ID != "more" || !strings.HasSuffix(more.Body, want) || more.Title != "3 more upstream changes outside the imported patterns" {
			t.Errorf("got %q %q:\n%s", more.ID, more.Title, more.Body)
		}
	})
	t.Run("the last names no upstream window", func(t *testing.T) {
		if more.Upstream != "" || more.From != "" || more.To != "" {
			t.Errorf("got %s %s..%s", more.Upstream, more.From, more.To)
		}
	})
}

func TestNoticesRefuse(t *testing.T) {
	t.Run("a head that is not a 40-hex commit", func(t *testing.T) {
		u := newWatchUpstream()
		u.heads[sonarrRp] = strings.Repeat("4", 64)
		if _, err := tryNotices(t, u, watchManifest()); err == nil || !strings.Contains(err.Error(), "is not a 40-hex commit") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("a branch the upstream lacks", func(t *testing.T) {
		u := newWatchUpstream()
		u.heads[sonarrRp] = ""
		if _, err := tryNotices(t, u, watchManifest()); err == nil || !strings.Contains(err.Error(), sonarrRp+" develop head: not found") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("a stem outside the watched form", func(t *testing.T) {
		u := newWatchUpstream()
		u.atHead(trashRepo, sonarrCF+"/Bad Name.json", cfJSON("b", "x", 1))
		if _, err := tryNotices(t, u, watchManifest()); err == nil || !strings.Contains(err.Error(), "outside the watched stem form") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("a class with a bad pattern", func(t *testing.T) {
		m := watchManifest()
		m["watch"] = map[string]any{"classes": []any{map[string]any{"key": "a", "title": "a", "reason": "r", "stems": []string{"["}}}}
		if _, err := tryNotices(t, newWatchUpstream(), m); err == nil || !strings.Contains(err.Error(), "syntax error in pattern") {
			t.Errorf("got %v", err)
		}
	})
}

func TestReportBodyLeavesOutWholeSections(t *testing.T) {
	section := "```diff\n" + strings.Repeat("a", 10_000) + "\n```"
	r := &report{intro: "i", footer: "f", sections: slices.Repeat([]string{section}, 10)}
	body := r.body()
	t.Run("within the bound", func(t *testing.T) {
		if n := utf8.RuneCountInString(body); n > maxBodyRunes {
			t.Errorf("%d runes, over %d", n, maxBodyRunes)
		}
	})
	t.Run("ci accepts it", func(t *testing.T) {
		checkCIAccepts(t, []notice{{ID: "a", Title: "a", Body: body, Labels: []string{}, Upstream: "sonarr", From: recordedP, To: commitH}})
	})
	t.Run("says what it left out and ends on the footer", func(t *testing.T) {
		if !strings.Contains(body, "\n\n4 more changes are too long to list here") || !strings.HasSuffix(body, "\n\nf\n") {
			t.Errorf("tail %q", body[len(body)-120:])
		}
	})
}

func TestNoticeIDIsOneCIAccepts(t *testing.T) {
	idRE := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	for _, c := range []struct{ name, key, want string }{
		{"a key ci accepts is the id", "trash-guides-cf-hfr", "trash-guides-cf-hfr"},
		{"a stem with a dot", "trash-guides-cf-dd.plus", ""},
		{"a stem with a plus", "trash-guides-cf-dd+", ""},
		{"a long stem", "trash-guides-cf-" + strings.Repeat("x", 80), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := noticeID(c.key)
			if !idRE.MatchString(got) || len(got) > 64 || c.want != "" && got != c.want {
				t.Errorf("noticeID(%q) = %q", c.key, got)
			}
		})
	}
	t.Run("keys that slug alike keep apart", func(t *testing.T) {
		if a, b := noticeID("trash-guides-cf-dd.plus"), noticeID("trash-guides-cf-dd_plus"); a == b {
			t.Errorf("both %q", a)
		}
	})
}

func TestLineDiff(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b []string
		want []string
	}{
		{"equal", []string{"x", "y"}, []string{"x", "y"}, nil},
		{"replace in the middle", []string{"a", "b", "c"}, []string{"a", "B", "c"}, []string{"- b", "+ B"}},
		{"insert", []string{"a", "c"}, []string{"a", "b", "c"}, []string{"+ b"}},
		{"delete and keep order", []string{"a", "b", "c", "d"}, []string{"a", "d", "e"}, []string{"- b", "- c", "+ e"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := lineDiff(c.a, c.b); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCodeSpanQuotesUpstreamText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain", "`plain`"},
		{"a`b", "``a`b``"},
		{"`x`", "`` `x` ``"},
		{"@user\nline", "`@user line`"},
		{"<!-- community-data id=a -->", "`<! -- community-data id=a -->`"},
		{"", "(empty)"},
	} {
		t.Run(c.in, func(t *testing.T) {
			if got := codeSpan(c.in); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	t.Run("a line break inside a line shows", func(t *testing.T) {
		if got := diffBlock([]string{"+ @\"a\n b\""}, 10); got != "```diff\n+ @\"a⏎ b\"\n```" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a block fence outruns the text", func(t *testing.T) {
		if got := diffBlock([]string{"+ ````"}, 10); !strings.HasPrefix(got, "`````diff\n") {
			t.Errorf("got %q", got)
		}
	})
}

func TestSpecLines(t *testing.T) {
	doc := func(name string, specs ...string) *cfDoc {
		return parseCF([]byte(`{"name": "` + name + `", "trash_scores": {"default": 5}, "specifications": [` + strings.Join(specs, ",") + `]}`))
	}
	const (
		title  = `{"name": "T", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true, "fields": {"value": "a"}}`
		retold = `{"name": "T", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true, "fields": {"value": "a"}, "trash_regex": "x"}`
		negate = `{"name": "T", "implementation": "ReleaseTitleSpecification", "negate": true, "required": false, "fields": {"value": "a"}}`
		size   = `{"name": "S", "implementation": "SizeSpecification", "negate": false, "required": false, "fields": {"min": 1, "max": 2}}`
		size2  = `{"name": "S", "implementation": "SizeSpecification", "negate": false, "required": false, "fields": {"max": 3, "min": 1}}`
		linked = `{"name": "T", "implementation": "www.example.com", "negate": false, "required": true, "fields": {"value": "a"}}`
	)
	for _, c := range []struct {
		name      string
		prev, cur *cfDoc
		want      []string
	}{
		{"unchanged but for scores and unread keys", doc("X", title), doc("X", retold), nil},
		{"name", doc("X", title), doc("Y", title), []string{"Name changed from `X` to `Y`."}},
		{"flags", doc("X", title), doc("X", negate), []string{"`T` (`ReleaseTitleSpecification`, negated): no longer required; now negated."}},
		{"fields other than value", doc("X", size), doc("X", size2), []string{"`S` (`SizeSpecification`): fields changed from `{\"max\":2,\"min\":1}` to `{\"max\":3,\"min\":1}`."}},
		{"implementation", doc("X", title), doc("X", linked), []string{"`T` (`www.example.com`, required): implementation changed from `ReleaseTitleSpecification` to `www.example.com`."}},
		{"removed", doc("X", title, size), doc("X", title), []string{"`S` (`SizeSpecification`): removed."}},
		{"a repeated name by its occurrence", doc("X", title, title), doc("X", title, negate), []string{"`T` (occurrence 2) (`ReleaseTitleSpecification`, negated): no longer required; now negated."}},
		{"unreadable", doc("X", title), parseCF([]byte("{")), []string{"The file is not a readable custom format: `unexpected end of JSON input`."}},
		{"a value in two spellings", doc("X", title), doc("X", strings.Replace(title, `"value": "a"`, `"value": "a", "Value": "b"`, 1)), []string{"The file is not a readable custom format: `specification 0: spec T: fields: keys \"value\" and \"Value\" differ only in case`."}},
		{"a spec with no negate", doc("X", title), doc("X", strings.Replace(title, `"negate": false, `, "", 1)), []string{"The file is not a readable custom format: `specification 0: spec T: negate is missing or null`."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := specLines(c.prev, c.cur); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// TestNoticeShowsWhatSurroundsAnImportedDeclaration: the watch hides an
// imported declaration from its type through its terminator, so its
// modifiers and the code right after it stay visible.
func TestNoticeShowsWhatSurroundsAnImportedDeclaration(t *testing.T) {
	t.Run("a modifier of an imported declaration stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		u.atHead(sonarrRp, parserPath, strings.Replace(watchParser, "private static readonly Regex SourceRegex", "internal static readonly Regex SourceRegex", 1))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "- private static readonly\n+ internal static readonly") {
			t.Errorf("got %v", got)
		}
	})
	t.Run("code right after an imported declaration's terminator stays visible", func(t *testing.T) {
		u := newWatchUpstream()
		after := func(n string) string {
			return strings.Replace(watchParser, "RegexOptions.IgnoreCase);", "RegexOptions.IgnoreCase); static int Count = "+n+";", 1)
		}
		u.put(sonarrRp, recordedP, parserPath, after("1"))
		u.atHead(sonarrRp, parserPath, after("2"))
		got := runNotices(t, u)
		if len(got) != 1 || !strings.Contains(got[0].Body, "- static int Count = 1;\n+ static int Count = 2;") {
			t.Errorf("got %v", got)
		}
	})
}
