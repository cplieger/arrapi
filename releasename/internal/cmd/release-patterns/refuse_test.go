package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/forgeapi/v3"
)

// repoRoot is the arrapi checkout's root, from this package's directory.
const repoRoot = "../../../.."

const (
	fixtureRecorded = "1111111111111111111111111111111111111111"
	fixtureHead     = "3333333333333333333333333333333333333333"
	fixtureDate     = "2001-02-03" // the import date the fixture's table records
	fixtureToday    = "2002-03-04" // the date a refresh that moves a commit records
	fixtureRepo     = "Arr/Arr"
	trashRepo       = "Trash/Guides"
	parserPath      = "src/Parser/QualityParser.cs"
	enumPath        = "src/Qualities/QualitySource.cs"
	cfPath          = "docs/json/sonarr/cf/strm.json"
	cfTrashID       = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	fixtureTest     = "src/Test/QualityParserFixture.cs"
	licensePath     = "LICENSE"
	fixtureLicense  = "The fixture's licence text.\n"
)

// fixtureParser is a QualityParser.cs in the arrs' shape with synthetic
// patterns: a free-spacing SourceRegex, and a pattern with a backreference,
// which the executor does not run and the fixture's override covers.
const fixtureParser = `namespace Arr
{
    public static class QualityParser
    {
        // the source table
        private static readonly Regex SourceRegex = new(@"\b(?:
                (?<disc>Disc|Dis-c)|
                (?<stream>STREAM[-_. ]X|STREAMX)
                )\b",
            RegexOptions.Compiled | RegexOptions.IgnoreCase | RegexOptions.IgnorePatternWhitespace);

        private static readonly Regex CrewRegex = new(@"-(?<crew>\w+)-\k<crew>$",
            RegexOptions.IgnoreCase | RegexOptions.Compiled);
    }
}
`

// crewPattern is CrewRegex's pattern, which the fixture's override was
// written from.
const crewPattern = `-(?<crew>\w+)-\k<crew>$`

const fixtureEnum = `namespace Arr
{
    public enum QualitySource
    {
        Unknown,
        Online
    }
}
`

const fixtureCF = `{
  "trash_id": "0a1b2c3d4e5f60718293a4b5c6d7e8f9",
  "name": "STRM",
  "specifications": [
    {"name": "Streamer", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true,
     "fields": {"value": "\\b(strm|streamer(hd)?)\\b"}},
    {"name": "Online", "implementation": "SourceSpecification", "negate": false, "required": false,
     "fields": {"value": 1}}
  ]
}
`

// fixtureTests is a parser test file in the arrs' NUnit shape.
const fixtureTests = `namespace Arr.Test
{
    public class QualityParserFixture
    {
        [TestCase("Name.One.STREAM-X", false)]
        public void should_read_stream(string title, bool proper)
        {
            ReadAndCheck(title, Kind.Stream, proper);
        }
    }
}
`

// fixtureTypes is releasename.go's Source declaration, which a manifest
// group or member must name.
const fixtureTypes = "package releasename\n\ntype Source uint8\n\nconst (\n\tSourceUnknown Source = iota\n\tDisc\n\tStream\n)\n"

// fixtureOverrides holds the CrewRegex override, written from its upstream
// text, and extra, which the "override unused" case names nowhere.
func fixtureOverrides(extra string) string {
	src := "package upstream\n\nvar overrideCrew = override{upstream: \"" + patternSHA256(crewPattern) + "\"}\n"
	if extra != "" {
		src += "\nvar " + extra + " = override{upstream: \"" + patternSHA256("gone") + "\"}\n"
	}
	return src
}

// fixtureUpstream declares repo at branch, with the fixture's licence file.
func fixtureUpstream(repo, branch string) map[string]any {
	return map[string]any{"repo": repo, "branch": branch, "license": map[string]any{"path": licensePath, "sha256": patternSHA256(fixtureLicense)}}
}

func fixtureManifest() map[string]any {
	return map[string]any{
		"version": 1,
		"upstreams": map[string]any{
			"trash-guides": fixtureUpstream(trashRepo, "master"),
			"sonarr":       fixtureUpstream(fixtureRepo, "develop"),
		},
		"symbols": []any{
			map[string]any{
				"id": "source/episode", "upstream": "sonarr", "path": parserPath, "symbol": "SourceRegex",
				"kind": "regex", "options": []string{"IgnoreCase", "IgnorePatternWhitespace"},
				"groups": map[string]string{"disc": "Disc", "stream": "Stream"},
			},
			map[string]any{
				"id": "group/release/episode", "upstream": "sonarr", "path": parserPath, "symbol": "CrewRegex",
				"kind": "regex", "options": []string{"IgnoreCase"}, "override": "overrideCrew",
			},
			map[string]any{
				"id": "source-enum/episode", "upstream": "sonarr", "path": enumPath, "symbol": "QualitySource",
				"kind": "enum", "members": map[string][]string{"Unknown": {"SourceUnknown"}, "Online": {"Stream"}},
			},
		},
		"custom_formats": []any{
			map[string]any{"id": "streaming/strm", "label": "STRM", "files": map[string]any{
				"sonarr": map[string]any{"path": cfPath, "trash_id": cfTrashID, "specs": []string{"Streamer", "Online"}},
			}},
		},
		"fixtures": []any{
			map[string]any{"id": "quality/episode", "upstream": "sonarr", "path": fixtureTest},
		},
	}
}

// fixture is one fake upstream and one checkout root to generate into.
// files hold every commit's content; atHead overrides it at fixtureHead,
// where an empty body is a deleted file.
type fixture struct {
	root     string
	date     string            // the import date patterns_gen.go records
	files    map[string]string // "<repo>/<path>" -> body
	atHead   map[string]string
	statuses map[string]int
	heads    map[string]string // repo -> the commit its branch names
	manifest map[string]any
	recorded map[string]string // repo -> the commit patterns_gen.go records
	extra    string            // an override no entry names
	mu       sync.Mutex
	apiAuth  []string
	rawAuth  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		root: t.TempDir(),
		date: fixtureDate,
		files: map[string]string{
			fixtureRepo + "/" + parserPath:  fixtureParser,
			fixtureRepo + "/" + enumPath:    fixtureEnum,
			trashRepo + "/" + cfPath:        fixtureCF,
			fixtureRepo + "/" + fixtureTest: fixtureTests,
			fixtureRepo + "/" + licensePath: fixtureLicense,
			trashRepo + "/" + licensePath:   fixtureLicense,
		},
		atHead:   map[string]string{},
		statuses: map[string]int{},
		heads:    map[string]string{fixtureRepo: fixtureHead, trashRepo: fixtureHead},
		manifest: fixtureManifest(),
		recorded: map[string]string{fixtureRepo: fixtureRecorded, trashRepo: fixtureRecorded},
	}
}

func (f *fixture) body(repo, ref, p string) (string, bool) {
	key := repo + "/" + p
	if ref == fixtureHead {
		if body, ok := f.atHead[key]; ok {
			return body, body != ""
		}
	}
	body, ok := f.files[key]
	return body, ok
}

func (f *fixture) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/repos/"); ok {
			f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
			f.api(w, r, rest)
			return
		}
		f.rawAuth = append(f.rawAuth, r.Header.Get("Authorization"))
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/raw/"), "/", 4)
		if len(parts) < 4 {
			http.NotFound(w, r)
			return
		}
		repo := parts[0] + "/" + parts[1]
		if code := f.statuses[repo+"/"+parts[3]]; code != 0 {
			w.WriteHeader(code)
			return
		}
		body, ok := f.body(repo, parts[2], parts[3])
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// api answers git/ref/heads/<branch> with the repository's head, whatever the
// branch, and the contents API for one directory.
func (f *fixture) api(w http.ResponseWriter, r *http.Request, rest string) {
	if repo, branch, ok := strings.Cut(rest, "/git/ref/heads/"); ok {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ref": "refs/heads/" + branch, "object": map[string]string{"sha": f.heads[repo], "type": "commit"},
		})
		return
	}
	repo, dir, _ := strings.Cut(rest, "/contents/")
	ref := r.URL.Query().Get("ref")
	entries := []dirEntry{}
	for key := range f.files {
		p, ok := strings.CutPrefix(key, repo+"/")
		if body, live := f.body(repo, ref, p); ok && live && path.Dir(p) == dir {
			entries = append(entries, dirEntry{Path: p, Type: "file", SHA: patternSHA256(body)[:40]})
		}
	}
	for key, body := range f.atHead {
		p, ok := strings.CutPrefix(key, repo+"/")
		if _, base := f.files[key]; ok && !base && body != "" && ref == fixtureHead && path.Dir(p) == dir {
			entries = append(entries, dirEntry{Path: p, Type: "file", SHA: patternSHA256(body)[:40]})
		}
	}
	_ = json.NewEncoder(w).Encode(entries)
}

// recordedHeader is the header patterns_gen.go records an import in.
func recordedHeader(commits map[string]string, date string) string {
	var b strings.Builder
	b.WriteString("// Code generated by release-patterns generate; DO NOT EDIT.\n\n" + licenceHeader + "\n" + recordHeader + date + " at:\n")
	for _, repo := range slices.Sorted(maps.Keys(commits)) {
		b.WriteString(recordLine + repo + " " + commits[repo] + "\n")
	}
	return b.String() + "\npackage upstream\n"
}

// write writes the checkout, with a patterns_gen.go that holds only the
// header recording f.recorded and f.date.
func (f *fixture) write(t *testing.T) {
	t.Helper()
	b, err := json.Marshal(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		manifestFile: string(b),
		generated:    recordedHeader(f.recorded, f.date),
		typesFile:    fixtureTypes,
		overrideFile: fixtureOverrides(f.extra),
	}
	for name, body := range files {
		p := rootPath(f.root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// generate runs the command against the fake upstream.
func (f *fixture) generate(t *testing.T) (code int, stderr string) {
	t.Helper()
	srv := f.serve(t)
	var out, errOut bytes.Buffer
	code = run(t.Context(), []string{"generate", "-root", f.root, "-raw", srv.URL + "/raw", "-api", srv.URL + "/api"}, &out, &errOut)
	return code, errOut.String()
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		files[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGenerateWritesTheTable(t *testing.T) {
	f := newFixture(t)
	f.write(t)
	code, stderr := f.generate(t)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	gen := readText(t, rootPath(f.root, generated))
	t.Run("the header keeps the recorded commits and date", func(t *testing.T) {
		if want := recordedHeader(f.recorded, fixtureDate); !strings.HasPrefix(gen, want) {
			t.Errorf("patterns_gen.go does not open with:\n%s\ngot:\n%s", want, gen)
		}
	})
	for _, want := range []string{
		`{ID: "source/episode",`, `SourceRegex, as published`, `Ported: "` + patternSHA256(crewPattern) + `"`,
		`(?<disc>Disc|Dis-c)|\n                (?<stream>STREAM[-_. ]X|STREAMX)\n`,
		`Options: netregex.Options{IgnoreCase: true, IgnorePatternWhitespace: true}`,
		`map[string]releasename.Source{"disc": releasename.Disc, "stream": releasename.Stream}`,
		"Pattern: `\\b(strm|streamer(hd)?)\\b`,",
		`Sources: []releasename.Source{releasename.Stream}`, `// members Unknown=0, Online=1`,
		`"github.com/cplieger/arrapi/v4/releasename/internal/table"`,
		`{ID: "streaming/strm", Label: "STRM", Kind: releasename.Episode, Specs: []table.Spec{`,
	} {
		if !strings.Contains(gen, want) {
			t.Errorf("patterns_gen.go lacks %s:\n%s", want, gen)
		}
	}
	if _, err := os.Stat(rootPath(f.root, upstreamFile)); err != nil {
		t.Errorf("no upstream snapshot: %v", err)
	}
	const wantCase = `{"name": "should_read_stream", "body": ["ReadAndCheck","title","Kind.Stream","proper"], "cases": [
      ["Name.One.STREAM-X",{"code":"false"}]`
	if fixtures := readText(t, rootPath(f.root, fixturesFile)); !strings.Contains(fixtures, wantCase) {
		t.Errorf("fixtures.json lacks the test case:\n%s", fixtures)
	}
}

// TestUpstreamsTakeGitHubNames accepts the owner/repo and branch names the
// arrs' own repositories carry, a dash in a branch included.
func TestUpstreamsTakeGitHubNames(t *testing.T) {
	license := licenseDecl{Path: licensePath, SHA256: patternSHA256(fixtureLicense)}
	m := &manifest{Upstreams: map[string]upstreamDecl{
		upstreamTrash: {Repo: "TRaSH-Guides/Guides", Branch: "master", License: license},
		"sonarr":      {Repo: "Sonarr/Sonarr", Branch: "v5-develop", License: license},
	}}
	if err := m.validateUpstreams(); err != nil {
		t.Fatal(err)
	}
}

// TestImportRefusesDrift has one subtest per refusal: generate exits
// non-zero, names the reason and leaves every byte of the checkout as it
// was.
func TestImportRefusesDrift(t *testing.T) {
	setSymbol := func(f *fixture, i int, key string, v any) {
		f.manifest["symbols"].([]any)[i].(map[string]any)[key] = v
	}
	sonarr := func(f *fixture) map[string]any {
		return f.manifest["upstreams"].(map[string]any)["sonarr"].(map[string]any)
	}
	setUpstream := func(f *fixture, repo, branch string) {
		f.manifest["upstreams"].(map[string]any)["sonarr"] = fixtureUpstream(repo, branch)
	}
	cfFile := func(f *fixture) map[string]any {
		formats := f.manifest["custom_formats"].([]any)
		return formats[0].(map[string]any)["files"].(map[string]any)["sonarr"].(map[string]any)
	}
	const otherLicense = "Another licence text.\n"
	cases := []struct {
		name   string
		change func(*fixture)
		want   string
	}{
		{"a recorded commit missing", func(f *fixture) { delete(f.recorded, fixtureRepo) }, "records no commit of " + fixtureRepo},
		{"a recorded repository not imported", func(f *fixture) { f.recorded["Other/Repo"] = fixtureRecorded }, "records Other/Repo, which the manifest does not import"},
		{"a recorded commit not 40 hex", func(f *fixture) { f.recorded[trashRepo] = "master" }, `header line "//   - ` + trashRepo + ` master" is not "//   - <owner>/<repo> <commit>" with a 40-hex commit`},
		{"a header with no import date", func(f *fixture) { f.date = "3 Feb 2001" }, `no "// Imported from patterns.manifest.json on <yyyy-mm-dd> at:" header`},
		{"two upstreams for one repository", func(f *fixture) {
			f.manifest["upstreams"].(map[string]any)["other"] = fixtureUpstream(fixtureRepo, "main")
		}, "both name " + fixtureRepo},
		{"no trash-guides upstream", func(f *fixture) { delete(f.manifest["upstreams"].(map[string]any), "trash-guides") }, "no trash-guides upstream"},
		{"a repository with a dot-dot segment", func(f *fixture) { setUpstream(f, "../..", "develop") }, `repo "../..": ` + forgeapi.CodeRepoRefInvalid},
		{"a repository with a dot segment", func(f *fixture) { setUpstream(f, "a/.", "develop") }, `repo "a/.": ` + forgeapi.CodeRepoRefInvalid},
		{"a branch with a dot-dot segment", func(f *fixture) { setUpstream(f, fixtureRepo, "../x") }, `branch "../x": ` + forgeapi.CodeRefInvalid},
		{"an upstream with no licence", func(f *fixture) { delete(sonarr(f), "license") }, "upstream sonarr: needs a license path and its 64-hex sha256"},
		{"a licence sha256 that is not 64 hex", func(f *fixture) {
			sonarr(f)["license"] = map[string]any{"path": licensePath, "sha256": "abc"}
		}, "upstream sonarr: needs a license path and its 64-hex sha256"},
		{"a licence file changed", func(f *fixture) {
			f.files[fixtureRepo+"/"+licensePath] = otherLicense
		}, "license/sonarr: LICENSE at " + fixtureRecorded + " has sha256 " + patternSHA256(otherLicense) + ", not the manifest's " + patternSHA256(fixtureLicense)},
		{"a licence file missing", func(f *fixture) { delete(f.files, trashRepo+"/"+licensePath) }, "license/trash-guides: fetch"},
		{"fetch not 200", func(f *fixture) { f.statuses[fixtureRepo+"/"+enumPath] = http.StatusBadGateway }, "status 502"},
		{"cf path missing", func(f *fixture) { delete(f.files, trashRepo+"/"+cfPath) }, "streaming/strm: " + cfPath + " missing"},
		{"cf path moved", func(f *fixture) {
			f.files[trashRepo+"/docs/json/sonarr/cf/streamer.json"] = f.files[trashRepo+"/"+cfPath]
			delete(f.files, trashRepo+"/"+cfPath)
		}, "missing: moved to docs/json/sonarr/cf/streamer.json"},
		{"cf replaced", func(f *fixture) { cfFile(f)["trash_id"] = "00000000000000000000000000000000" }, "replaced upstream"},
		{"cf composition changed", func(f *fixture) { cfFile(f)["specs"] = []string{"Streamer", "Online", "Offline"} }, "composition changed; review the CF and update the manifest"},
		{"source value outside enum", func(f *fixture) {
			f.files[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `"value": 1}`, `"value": 7}`, 1)
		}, "Source value 7 is outside the arr's enum"},
		{"symbol renamed", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "SourceRegex", "SourceRegexV2", 1)
		}, "SourceRegex: renamed or removed"},
		{"source groups changed", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, `(?<stream>STREAM[-_. ]X|STREAMX)`, `(?<stream>STREAM[-_. ]X|STREAMX)|(?<tape>TAPE)`, 1)
		}, "named groups changed: upstream [disc stream tape], manifest [disc stream]"},
		{"override hash changed", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, `\w+)-`, `\w*)-`, 1)
		}, "update override overrideCrew"},
		{"override unused", func(f *fixture) { f.extra = "overrideGone" }, "overrideGone: serves no manifest entry"},
		{"override missing", func(f *fixture) { setSymbol(f, 1, "override", "overrideNone") }, "no override overrideNone in " + overrideFile},
		{"a format upstream with no kind's enum", func(f *fixture) { setSymbol(f, 2, "id", "source-enum/other") }, `format streaming/strm has no source-enum/episode or source-enum/movie symbol from "sonarr"`},
		{"override declares groups", func(f *fixture) { setSymbol(f, 1, "captures", []string{"crew"}) }, "an override's groups are pinned by its hash, not declared"},
		{"unsupported pattern", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, `(?<disc>Disc|Dis-c)`, `(?<disc>(?>Disc)|Dis-c)`, 1)
		}, "the executor does not run (?>D: add an override"},
		{"group in a loop that can match empty", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, `(?<disc>Disc|Dis-c)`, `(?<disc>Disc|Dis-c|)+`, 1)
		}, "the executor does not run a named group in a loop that can match empty: add an override"},
		{"unsupported option", func(f *fixture) {
			f.files[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "RegexOptions.IgnoreCase | RegexOptions.Compiled);", "RegexOptions.IgnoreCase | RegexOptions.Multiline);", 1)
		}, "RegexOptions.Multiline is not supported"},
		{"unsupported cf pattern", func(f *fixture) {
			f.files[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `streamer(hd)?`, `streamer(hd)?\\1`, 1)
		}, "the executor does not run a backreference"},
		{"options changed", func(f *fixture) { setSymbol(f, 0, "options", []string{"IgnoreCase"}) }, "options changed"},
		{"fixture missing", func(f *fixture) { delete(f.files, fixtureRepo+"/"+fixtureTest) }, "quality/episode: fetch"},
		{"fixture has no test case", func(f *fixture) {
			f.files[fixtureRepo+"/"+fixtureTest] = strings.Replace(fixtureTests, "[TestCase(", "[Ignore(", 1)
		}, "no [TestCase] method: renamed or removed"},
		{"enum members changed", func(f *fixture) {
			f.files[fixtureRepo+"/"+enumPath] = strings.Replace(fixtureEnum, "Online\n", "Online,\n        Offline\n", 1)
		}, "members changed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.change(f)
			f.write(t)
			before := snapshot(t, f.root)
			code, stderr := f.generate(t)
			if code == 0 {
				t.Errorf("exit 0, want a refusal")
			}
			if !strings.Contains(stderr, c.want) {
				t.Errorf("stderr %q lacks %q", stderr, c.want)
			}
			if after := snapshot(t, f.root); !maps.Equal(after, before) {
				t.Errorf("generate wrote files despite refusing")
			}
		})
	}
}
