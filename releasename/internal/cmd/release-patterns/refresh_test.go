package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/forgeapi/v3"
)

// refreshModule is f's checkout root, generated at the recorded commits,
// with labels.json recorded by fakeGolden.
type refreshModule struct {
	f         *fixture
	goldenErr error // what the golden run fails with, when set
	noGolden  bool  // the golden run records nothing
	sameLabel bool  // the golden run records the committed labels again
	root      string
	modules   []string // the module each golden run recorded in
}

func newRefreshModule(t *testing.T) *refreshModule {
	t.Helper()
	m := &refreshModule{f: newFixture(t)}
	m.root = m.f.root
	m.f.write(t)
	if code, stderr := m.f.generate(t); code != 0 {
		t.Fatalf("generate: exit %d: %s", code, stderr)
	}
	if err := fakeGolden(t.Context(), m.root); err != nil {
		t.Fatal(err)
	}
	return m
}

// fakeGolden records labels.json as a digest of the snapshots it reads, so
// labels move with the imported patterns and test cases and not with the
// recorded commits.
func fakeGolden(_ context.Context, module string) error {
	var sums []string
	for _, name := range []string{upstreamFile, fixturesFile} {
		b, err := os.ReadFile(rootPath(module, name))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		sums = append(sums, hex.EncodeToString(sum[:]))
	}
	return os.WriteFile(rootPath(module, labelsFile), []byte(strings.Join(sums, "\n")+"\n"), 0o600)
}

// regenerate generates the module again after a change to f's files.
func (m *refreshModule) regenerate(t *testing.T) {
	t.Helper()
	if code, stderr := m.f.generate(t); code != 0 {
		t.Fatalf("generate: exit %d: %s", code, stderr)
	}
	if err := fakeGolden(t.Context(), m.root); err != nil {
		t.Fatal(err)
	}
}

// staged lists what a refresh left beside out besides out itself.
func staged(t *testing.T, out string) []string {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(filepath.Dir(filepath.Clean(out)), ".proposal-*"))
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// refresh runs refresh into a fresh out directory, named with a trailing
// separator, and returns it.
func (m *refreshModule) refresh(t *testing.T, token string) (string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "proposal") + string(filepath.Separator)
	return out, m.refreshInto(t, out, token)
}

func (m *refreshModule) refreshInto(t *testing.T, out, token string) error {
	t.Helper()
	srv := m.f.serve(t)
	r := refreshRun{
		root: m.root, out: out, up: newUpstream(srv.URL+"/raw", clientOn(t, m.f.github(t), token)),
		golden: func(ctx context.Context, module string) error {
			m.modules = append(m.modules, module)
			switch {
			case m.goldenErr != nil || m.noGolden:
				return m.goldenErr
			case m.sameLabel:
				return os.WriteFile(rootPath(module, labelsFile), []byte(readText(t, rootPath(m.root, labelsFile))), 0o600)
			}
			return fakeGolden(ctx, module)
		},
		today: func() string { return fixtureToday },
	}
	return r.run(t.Context(), &bytes.Buffer{})
}

func readProposal(t *testing.T, out string) (changes []string, notices []notice) {
	t.Helper()
	var doc struct{ Changes []string }
	readJSONFile(t, filepath.Join(out, "proposal.json"), &doc)
	name := filepath.Join(out, "notices.json")
	readJSONFile(t, name, &notices)
	if err := ciRefusal([]byte(readText(t, name))); err != nil {
		t.Errorf("ci refuses notices.json: %v", err)
	}
	return doc.Changes, notices
}

func readJSONFile(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func readText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// proposed is the proposal's copy of the file at a slash path under the
// root.
func proposed(t *testing.T, out, name string) string {
	t.Helper()
	return readText(t, filepath.Join(out, "files", filepath.FromSlash(name)))
}

// proposalFiles lists the slash paths under out/files.
func proposalFiles(t *testing.T, out string) []string {
	t.Helper()
	var paths []string
	for name := range snapshot(t, filepath.Join(out, "files")) {
		rel, err := filepath.Rel(filepath.Join(out, "files"), name)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	slices.Sort(paths)
	return paths
}

// TestRefreshProposesNothingWhenOnlyTheCommitsMove: the moved commits also
// move the recorded date, and neither makes a change to propose.
func TestRefreshProposesNothingWhenOnlyTheCommitsMove(t *testing.T) {
	m := newRefreshModule(t)
	before := snapshot(t, m.root)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("an empty proposal and notice list", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "proposal.json")); got != "{\"changes\":[]}\n" {
			t.Errorf("proposal.json %q", got)
		}
		if got := readText(t, filepath.Join(out, "notices.json")); got != "[]\n" {
			t.Errorf("notices.json %q", got)
		}
	})
	t.Run("no files, title or body", func(t *testing.T) {
		for _, name := range []string{"files", "title", "body.md"} {
			if _, err := os.Stat(filepath.Join(out, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("the module is left as it was", func(t *testing.T) {
		if !maps.Equal(snapshot(t, m.root), before) {
			t.Error("refresh wrote the module")
		}
	})
}

func TestRefreshProposesAPatternChange(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `streamer(hd)?`, `streamer(hd|uhd)?`, 1)
	before := snapshot(t, m.root)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	want := []string{generated, upstreamFile, labelsFile}
	if !slices.Equal(changes, want) {
		t.Fatalf("changes %v, want %v", changes, want)
	}
	t.Run("files holds exactly the listed paths", func(t *testing.T) {
		if got := proposalFiles(t, out); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("files %v", got)
		}
	})
	t.Run("the table holds the head's pattern and records the heads on today's date", func(t *testing.T) {
		gen := proposed(t, out, generated)
		if !strings.Contains(gen, `streamer(hd|uhd)?`) || !strings.HasPrefix(gen, recordedHeader(m.f.heads, fixtureToday)) {
			t.Errorf("patterns_gen.go:\n%s", gen)
		}
	})
	t.Run("labels are recorded in a module copy holding the new table", func(t *testing.T) {
		if len(m.modules) != 1 || m.modules[0] == m.root {
			t.Fatalf("golden ran in %v", m.modules)
		}
		if proposed(t, out, labelsFile) == readText(t, rootPath(m.root, labelsFile)) {
			t.Error("labels.json did not move with the pattern")
		}
	})
	t.Run("a feat title and a body naming the compare", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "feat: update the release-name patterns from upstream\n" {
			t.Errorf("title %q", got)
		}
		body := readText(t, filepath.Join(out, "body.md"))
		if !strings.Contains(body, "https://github.com/"+trashRepo+"/compare/"+fixtureRecorded+"..."+fixtureHead) {
			t.Errorf("body:\n%s", body)
		}
	})
	t.Run("no notice", func(t *testing.T) {
		if len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
	t.Run("the module is left as it was", func(t *testing.T) {
		if !maps.Equal(snapshot(t, m.root), before) {
			t.Error("refresh wrote the module")
		}
	})
	t.Run("no staging directory is left", func(t *testing.T) {
		if left := staged(t, out); len(left) != 0 {
			t.Errorf("left %v", left)
		}
	})
}

// TestRefreshTellsTheRecordFromTheImport: only the import record (the date
// and the commit lines) is read as the record, so a commit string inside
// imported text is content.
func TestRefreshTellsTheRecordFromTheImport(t *testing.T) {
	t.Run("a pattern holding the recorded commit is no change", func(t *testing.T) {
		m := newRefreshModule(t)
		m.f.files[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `streamer(hd)?`, `streamer(hd)?|`+fixtureRecorded, 1)
		m.regenerate(t)
		out, err := m.refresh(t, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := readText(t, filepath.Join(out, "proposal.json")); got != "{\"changes\":[]}\n" {
			t.Errorf("proposal.json %q", got)
		}
	})
	t.Run("a test case moving from the recorded to the head commit is a change", func(t *testing.T) {
		m := newRefreshModule(t)
		m.f.files[fixtureRepo+"/"+fixtureTest] = strings.Replace(fixtureTests, "Name.One.STREAM-X", "Name."+fixtureRecorded, 1)
		m.regenerate(t)
		m.f.atHead[fixtureRepo+"/"+fixtureTest] = strings.Replace(fixtureTests, "Name.One.STREAM-X", "Name."+fixtureHead, 1)
		m.sameLabel = true
		out, err := m.refresh(t, "")
		if err != nil {
			t.Fatal(err)
		}
		if changes, _ := readProposal(t, out); !slices.Contains(changes, fixturesFile) {
			t.Fatalf("changes %v, want fixtures.json among them", changes)
		}
		if got := readText(t, filepath.Join(out, "title")); got != "test: update the upstream release-name test cases\n" {
			t.Errorf("title %q", got)
		}
	})
}

// TestCompareStripsTheRecordFromTheTableOnly: a snapshot holding text in the
// record's form is compared as it is.
func TestCompareStripsTheRecordFromTheTableOnly(t *testing.T) {
	record := func(date, commit string) string {
		return "x\n" + recordHeader + date + " at:\n" + recordLine + "a/b " + commit + "\n\ny\n"
	}
	root := t.TempDir()
	for _, name := range []string{generated, upstreamFile} {
		p := rootPath(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(record(fixtureDate, fixtureRecorded)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	next := []byte(record(fixtureToday, fixtureHead))
	changed, err := compare(root, []namedFile{{generated, next}, {upstreamFile, next}})
	if err != nil {
		t.Fatal(err)
	}
	moved := map[string]bool{}
	for _, f := range changed {
		moved[f.name] = f.moved
	}
	if want := map[string]bool{generated: false, upstreamFile: true}; !maps.Equal(moved, want) {
		t.Errorf("moved %v, want %v", moved, want)
	}
}

// TestRefreshKeepsTheDateWhenNoCommitMoves: a table edited by hand is
// proposed back as generated, at the commits and date it records.
func TestRefreshKeepsTheDateWhenNoCommitMoves(t *testing.T) {
	m := newRefreshModule(t)
	for repo := range m.f.heads {
		m.f.heads[repo] = fixtureRecorded
	}
	name := rootPath(m.root, generated)
	committed := readText(t, name)
	edited := strings.Replace(committed, `streamer(hd)?`, `streamer(uhd)?`, 1)
	if err := os.WriteFile(name, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if changes, _ := readProposal(t, out); !slices.Equal(changes, []string{generated}) {
		t.Fatalf("changes %v, want %v", changes, []string{generated})
	}
	if gen := proposed(t, out, generated); gen != committed || !strings.HasPrefix(gen, recordedHeader(m.f.recorded, fixtureDate)) {
		t.Errorf("patterns_gen.go:\n%s", gen)
	}
}

func TestRefreshProposesTheCommitsWhenNoticesAreListed(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "    }\n}\n", "        public static void Reset() { }\n    }\n}\n", 1)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	if want := []string{generated}; !slices.Equal(changes, want) {
		t.Fatalf("changes %v, want %v", changes, want)
	}
	t.Run("the logic notice", func(t *testing.T) {
		if len(notices) != 1 {
			t.Fatalf("notices %v", ids(notices))
		}
		n := notices[0]
		if n.ID != "sonarr-logic-qualityparser-cs" || n.Upstream != "sonarr" || n.From != fixtureRecorded || n.To != fixtureHead {
			t.Errorf("got %+v", n)
		}
	})
	t.Run("a chore title and a body saying the merge closes the notices", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "chore: record the upstream commits the release-name notices were read at\n" {
			t.Errorf("title %q", got)
		}
		body := readText(t, filepath.Join(out, "body.md"))
		if !strings.Contains(body, "\n1 notice lists an upstream change outside the import, as a `community-data` issue.") || !strings.Contains(body, "Only the recorded commits change") {
			t.Errorf("body:\n%s", body)
		}
	})
}

func TestRefreshProposesATestCaseChange(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[fixtureRepo+"/"+fixtureTest] = strings.Replace(fixtureTests, "        [TestCase(\"Name.One.STREAM-X\", false)]\n",
		"        [TestCase(\"Name.One.STREAM-X\", false)]\n        [TestCase(\"Name.Two.STREAMX\", false)]\n", 1)
	committed := readText(t, rootPath(m.root, generated))
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	if !slices.Contains(changes, fixturesFile) {
		t.Fatalf("changes %v, want fixtures.json among them", changes)
	}
	t.Run("the table moves only by its record", func(t *testing.T) {
		swap := strings.NewReplacer(fixtureRecorded, fixtureHead, recordHeader+fixtureDate+" at:", recordHeader+fixtureToday+" at:")
		if gen := proposed(t, out, generated); gen != swap.Replace(committed) {
			t.Errorf("patterns_gen.go:\n%s", gen)
		}
	})
	t.Run("a test title and a body naming no commit-only change", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "test: update the upstream release-name test cases\n" {
			t.Errorf("title %q", got)
		}
		if body := readText(t, filepath.Join(out, "body.md")); strings.Contains(body, "Only the recorded commits change") {
			t.Errorf("body:\n%s", body)
		}
	})
	t.Run("no notice", func(t *testing.T) {
		if len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
}

func TestRefreshRefuses(t *testing.T) {
	t.Run("an out that exists", func(t *testing.T) {
		m := newRefreshModule(t)
		out := t.TempDir()
		if err := m.refreshInto(t, out+string(filepath.Separator), ""); err == nil || err.Error() != out+" exists" {
			t.Errorf("got %v, want %q", err, out+" exists")
		}
	})
	for _, c := range []struct {
		name   string
		change func(*refreshModule)
		want   string
	}{
		{"an import refused at the head", func(m *refreshModule) {
			m.f.atHead[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "SourceRegex", "SourceRegexV2", 1)
		}, "SourceRegex: renamed or removed"},
		{"a licence changed at the head", func(m *refreshModule) {
			m.f.atHead[trashRepo+"/"+licensePath] = otherLicense
		}, "license/trash-guides: LICENSE at " + fixtureHead + " has sha256 " + otherSHA256 + ", not the manifest's " + licenseSHA256},
		{"a head that is not a 40-hex commit", func(m *refreshModule) { m.f.heads[trashRepo] = strings.Repeat("4", 64) }, "is not a 40-hex commit"},
		{"a branch the upstream lacks", func(m *refreshModule) { m.f.heads[trashRepo] = "" }, trashRepo + " master head: not found"},
		{"labels that cannot be recorded", func(m *refreshModule) { m.goldenErr = errors.New("exit status 1") }, "re-record " + labelsFile + ": exit status 1"},
		{"a golden run that records no labels", func(m *refreshModule) { m.noGolden = true }, "re-record " + labelsFile + ": the golden run wrote none"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newRefreshModule(t)
			c.change(m)
			out, err := m.refresh(t, "")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("out: %v, want nothing written", err)
			}
			if left := staged(t, out); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

func TestRefreshTokenReachesTheAPIOnly(t *testing.T) {
	m := newRefreshModule(t)
	m.f.mu.Lock()
	m.f.rawAuth = nil
	m.f.mu.Unlock()
	if _, err := m.refresh(t, "s3cret"); err != nil {
		t.Fatal(err)
	}
	sent := m.f.forge.Requests()
	for _, r := range sent {
		if !r.Authorized {
			t.Errorf("API request %s without Authorization", r.Route)
		}
	}
	m.f.mu.Lock()
	raw := slices.Clone(m.f.rawAuth)
	m.f.mu.Unlock()
	for _, h := range raw {
		if h != "" {
			t.Errorf("raw request with Authorization %q", h)
		}
	}
	if len(sent) == 0 || len(raw) == 0 {
		t.Errorf("api %d, raw %d requests", len(sent), len(raw))
	}
}

// TestRunOpensTheForgeWithTheRunsToken: refresh opens its client with
// GITHUB_TOKEN, and generate an anonymous one whatever the environment holds.
func TestRunOpensTheForgeWithTheRunsToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "s3cret")
	dir := t.TempDir()
	for _, c := range []struct {
		token string
		args  []string
	}{
		{"", []string{"generate", "-root", dir}},
		{"s3cret", []string{"refresh", "-root", dir, "-out", filepath.Join(dir, "out")}},
	} {
		t.Run(c.args[0], func(t *testing.T) {
			var got []string
			open := func(_ context.Context, token string) (*forgeapi.Client, error) {
				got = append(got, token)
				return nil, errors.New("no forge")
			}
			var stderr bytes.Buffer
			if code := run(t.Context(), c.args, open, &bytes.Buffer{}, &stderr); code != 1 || !strings.Contains(stderr.String(), ": no forge") {
				t.Errorf("exit %d, stderr %q", code, stderr.String())
			}
			if !slices.Equal(got, []string{c.token}) {
				t.Errorf("opened with %q, want %q", got, c.token)
			}
		})
	}
}

// ciRow is the arrapi row of REPOS in cplieger/ci's
// scripts/community_data_refresh.py, which checks every proposal.
var ciRow = struct {
	paths     []string
	upstreams map[string]string
	labels    []string
}{
	paths: []string{
		"releasename/upstream/patterns_gen.go",
		"releasename/upstream/testdata/upstream.json",
		"releasename/upstream/testdata/golden/fixtures.json",
		"releasename/upstream/testdata/golden/labels.json",
	},
	upstreams: map[string]string{
		"trash-guides": "https://github.com/TRaSH-Guides/Guides",
		"sonarr":       "https://github.com/Sonarr/Sonarr",
		"radarr":       "https://github.com/Radarr/Radarr",
	},
	labels: []string{"candidate", "out-of-model"},
}

func TestRefreshMatchesCIsRow(t *testing.T) {
	m, err := loadManifest(rootPath(repoRoot, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("the proposed paths are the row's", func(t *testing.T) {
		var got []string
		for _, f := range rowFiles(&outputs{}, nil) {
			got = append(got, f.name)
		}
		if !slices.Equal(got, ciRow.paths) {
			t.Errorf("got %v, want %v", got, ciRow.paths)
		}
	})
	t.Run("each manifest upstream is the row's upstream of that name", func(t *testing.T) {
		got := map[string]string{}
		for name, u := range m.Upstreams {
			got[name] = "https://github.com/" + u.Repo
		}
		if !maps.Equal(got, ciRow.upstreams) {
			t.Errorf("got %v, want %v", got, ciRow.upstreams)
		}
	})
	t.Run("ci accepts each watch class's digest notice", func(t *testing.T) {
		w, err := newWatcher(m, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := range m.Watch.Classes {
			k := classKey(&m.Watch.Classes[i])
			t.Run(k.name, func(t *testing.T) {
				checkCIAccepts(t, []notice{newNotice(k, w.cfHeader(k), recordedP, commitH)})
			})
		}
	})
	t.Run("the notice labels are the row's", func(t *testing.T) {
		if got := []string{labelCandidate, labelOutOfModel}; !slices.Equal(got, ciRow.labels) {
			t.Errorf("got %v, want %v", got, ciRow.labels)
		}
	})
}

func refreshStep(t *testing.T) (before, script string) {
	t.Helper()
	flow := readText(t, rootPath(repoRoot, ".github/workflows/community-data-refresh.yaml"))
	before, step, ok := strings.Cut(flow, "\n      - name: Run the refresh\n")
	if !ok {
		t.Fatal("no step named Run the refresh")
	}
	step, _, _ = strings.Cut(step, "\n      - ")
	if !strings.Contains("\n"+step, "\n        shell: bash\n") {
		t.Fatal("the refresh step does not set shell: bash")
	}
	_, body, ok := strings.Cut(step, "        run: |\n")
	if !ok {
		t.Fatal("the refresh step has no run block")
	}
	var b strings.Builder
	for line := range strings.Lines(body) {
		text, in := strings.CutPrefix(line, "          ")
		if !in && strings.TrimSpace(line) != "" {
			break
		}
		b.WriteString(text)
	}
	return before, b.String()
}

// TestRefreshStepPausesWorkflowCommands runs the refresh step's script as the
// runner runs a bash step, with openssl and go stood in: setup-go's Go
// problem matcher goes and workflow commands pause before either stream of
// the refresh prints, and a failed openssl stops the step before it.
func TestRefreshStepPausesWorkflowCommands(t *testing.T) {
	before, script := refreshStep(t)
	for line := range strings.Lines(before) {
		field := strings.TrimPrefix(strings.TrimSpace(line), "- ")
		uses, ok := strings.CutPrefix(field, "uses: ")
		if (ok && !strings.HasPrefix(uses, "actions/checkout@") && !strings.HasPrefix(uses, "actions/setup-go@")) || strings.HasPrefix(field, "run:") {
			t.Errorf("a step before the refresh has %q, which can add a problem matcher the step does not remove", field)
		}
	}
	const stub = "the-openssl-stub-value"
	run := func(t *testing.T, opensslStatus int) (stdout, stderr, temp string, err error) {
		temp = filepath.Join(t.TempDir(), "runner temp")
		stubs := fmt.Sprintf("openssl() { [ \"$#:$1:$2:$3\" = 3:rand:-hex:16 ] || return 9; echo %s; return %d; }\ngo() { printf go; printf ' [%%s]' \"$@\"; echo; echo go-stderr >&2; }\n", stub, opensslStatus)
		file := filepath.Join(t.TempDir(), "step.sh")
		if err := os.WriteFile(file, []byte(stubs+script), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-eo", "pipefail", file)
		cmd.Env = append(os.Environ(), "RUNNER_TEMP="+temp)
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err = cmd.Run()
		return out.String(), errOut.String(), temp, err
	}
	t.Run("the matcher goes and commands pause before the refresh prints", func(t *testing.T) {
		stdout, stderr, temp, err := run(t, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := "::remove-matcher owner=go::\n::stop-commands::" + stub + "\n" +
			"go [-C] [releasename/internal/cmd/release-patterns] [run] [.] [refresh] [-root] [../../../..] [-out] [" + temp + "/proposal]\ngo-stderr\n"
		if stdout != want || stderr != "" {
			t.Errorf("the step printed %q and %q on stderr, want %q and nothing", stdout, stderr, want)
		}
	})
	t.Run("a failed openssl stops the step before the refresh", func(t *testing.T) {
		stdout, _, _, err := run(t, 1)
		if err == nil || strings.Contains(stdout, "go") {
			t.Errorf("the step went on (%v): %q", err, stdout)
		}
	})
}

func TestCopyModuleLeavesOutGit(t *testing.T) {
	root, dst := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{"go.mod": "module x\n", ".git/HEAD": "ref\n", "a/b.go": "package a\n"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyModule(root, dst); err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range snapshot(t, dst) {
		rel, _ := filepath.Rel(dst, name)
		got = append(got, filepath.ToSlash(rel))
	}
	slices.Sort(got)
	if want := []string{"a/b.go", "go.mod"}; !slices.Equal(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}
	t.Run("a destination inside the module is not copied into itself", func(t *testing.T) {
		inside := filepath.Join(root, "stage")
		if err := os.Mkdir(inside, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := copyModule(root, inside); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(inside, "stage")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stage/stage: %v", err)
		}
	})
}

// TestRunUsage: every subcommand needs -root, and refresh -out too.
func TestRunUsage(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		nil,
		{"generate"},
		{"generate", "-root", dir, "extra"},
		{"refresh"},
		{"refresh", "-out", dir},
		{"refresh", "-root", dir},
	} {
		t.Run(strings.ReplaceAll(strings.Join(args, " "), dir, "dir"), func(t *testing.T) {
			var stderr bytes.Buffer
			open := func(context.Context, string) (*forgeapi.Client, error) {
				t.Error("a usage error opened a forge client")
				return nil, errors.New("opened")
			}
			if code := run(t.Context(), args, open, &bytes.Buffer{}, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage:") {
				t.Errorf("exit %d, stderr %q", code, stderr.String())
			}
		})
	}
}

func TestProposalCountsItsNotices(t *testing.T) {
	const share = "release-patterns: 1 of 1 shared"
	m := &manifest{Upstreams: map[string]upstreamDecl{"sonarr": {Repo: fixtureRepo, Branch: "develop"}}}
	from, to := map[string]string{"sonarr": fixtureRecorded}, map[string]string{"sonarr": fixtureHead}
	changed := []changedFile{{name: generated, data: []byte("x")}}
	for _, c := range []struct {
		name, body, log string
		notices         int
	}{
		{"one notice", "\n1 notice lists an upstream change outside the import, as a `community-data` issue. Merging records the commits above, which closes that issue, so review it first.\n", "\n1 notice\n", 1},
		{"two notices", "\n2 notices list upstream changes outside the import, one `community-data` issue each. Merging records the commits above, which closes those issues, so review them first.\n", "\n2 notices\n", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := propose(m, from, to, share, changed, make([]notice, c.notices))
			if !strings.HasSuffix(p.body, c.body) {
				t.Errorf("body:\n%s\nwant it to end with:\n%s", p.body, c.body)
			}
			if got := p.log(m, from, to, share); !strings.HasSuffix(got, c.log) {
				t.Errorf("log:\n%s\nwant it to end with %q", got, c.log)
			}
		})
	}
}

// docDirectives are the //go:generate lines of upstream's doc.go.
func docDirectives(t *testing.T) []string {
	t.Helper()
	var lines []string
	for line := range strings.SplitSeq(readText(t, rootPath(repoRoot, upstreamDir+"/doc.go")), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "//go:generate ") {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestGoldenDirectiveIsDocGos holds recordLabels' -run pattern to the one
// doc.go directive that re-records labels.json, since go generate runs
// nothing and exits 0 when no directive matches.
func TestGoldenDirectiveIsDocGos(t *testing.T) {
	re := regexp.MustCompile(goldenDirective)
	var matched []string
	for _, line := range docDirectives(t) {
		if re.MatchString(line) {
			matched = append(matched, line)
		}
	}
	if len(matched) != 1 {
		t.Fatalf("%q selects %d directives: %q", goldenDirective, len(matched), matched)
	}
	t.Run("the directive re-records TestGoldenLabels", func(t *testing.T) {
		fields := strings.Fields(matched[0])
		i := slices.Index(fields, "-run")
		if !slices.Contains(fields, "UPDATE_GOLDEN=1") || !slices.Contains(fields, "test") || i < 0 || i+1 == len(fields) || fields[i+1] != "^TestGoldenLabels$" {
			t.Errorf("directive %q does not run go test -run ^TestGoldenLabels$ with UPDATE_GOLDEN=1", matched[0])
		}
	})
	t.Run("the upstream package declares TestGoldenLabels", func(t *testing.T) {
		names, err := filepath.Glob(rootPath(repoRoot, upstreamDir+"/*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		found := slices.ContainsFunc(names, func(name string) bool {
			return strings.Contains(readText(t, name), "\nfunc TestGoldenLabels(t *testing.T) {\n")
		})
		if !found {
			t.Error("no func TestGoldenLabels in " + upstreamDir)
		}
	})
}

// TestGenerateDirectiveRunsThisTool: doc.go's generate directive runs this
// package with -root at the checkout's root.
func TestGenerateDirectiveRunsThisTool(t *testing.T) {
	const tool = "releasename/internal/cmd/release-patterns"
	var found int
	for _, line := range docDirectives(t) {
		fields := strings.Fields(line)
		if !slices.Contains(fields, "generate") {
			continue
		}
		found++
		dir, root := slices.Index(fields, "-C"), slices.Index(fields, "-root")
		if dir < 0 || root < 0 || dir+1 == len(fields) || root+1 == len(fields) {
			t.Fatalf("directive %q names no -C or -root", line)
		}
		if got := path.Join(upstreamDir, fields[dir+1]); got != tool {
			t.Errorf("directive %q runs %s, not %s", line, got, tool)
		}
		if got := path.Join(tool, fields[root+1]); got != "." {
			t.Errorf("directive %q generates at %s, not the root", line, got)
		}
	}
	if found != 1 {
		t.Errorf("%d generate directives, want 1", found)
	}
}
