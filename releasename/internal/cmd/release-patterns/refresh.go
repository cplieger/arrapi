package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func runRefresh(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("refresh", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("out", "", "write the proposal to this directory, which must not exist")
	root := flags.String("root", "", "the arrapi checkout's root")
	raw := flags.String("raw", defaultRawBase, "base URL of raw upstream files")
	api := flags.String("api", defaultAPIBase, "base URL of the GitHub REST API")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *out == "" || *root == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	r := refreshRun{root: *root, out: *out, up: newUpstream(*raw, *api, os.Getenv("GITHUB_TOKEN")), golden: recordLabels, today: utcDate}
	if err := r.run(ctx, stdout); err != nil {
		fmt.Fprintln(stderr, "release-patterns refresh:", err)
		return 1
	}
	return 0
}

// refreshRun is one refresh; golden re-records labels.json in the module
// copy it is given.
type refreshRun struct {
	up        *upstream
	golden    func(ctx context.Context, module string) error
	today     func() string // the UTC date an import that moved records
	root, out string
}

// proposal is what refresh writes, in the format of cplieger/ci's
// docs/workflows.md.
type proposal struct {
	title, body string
	changes     []namedFile // by module slash path
	notices     []notice
}

func (r *refreshRun) run(ctx context.Context, log io.Writer) error {
	out := filepath.Clean(r.out)
	if err := checkAbsent(out); err != nil {
		return err
	}
	m, err := loadManifest(rootPath(r.root, manifestFile))
	if err != nil {
		return err
	}
	sets, err := readSets(r.root, m)
	if err != nil {
		return err
	}
	from, date, err := readRecorded(rootPath(r.root, generated), m)
	if err != nil {
		return err
	}
	to, err := heads(ctx, m, r.up)
	if err != nil {
		return err
	}
	if !maps.Equal(from, to) {
		date = r.today()
	}
	gen, err := buildAll(ctx, r.root, m, r.up, to, date)
	if err != nil {
		return err
	}
	labels, err := r.regolden(ctx, &gen)
	if err != nil {
		return err
	}
	w, err := newWatcher(m, r.up, from, to)
	if err != nil {
		return err
	}
	setN, err := setNotices(ctx, r.up, r.root, sets)
	if err != nil {
		return err
	}
	notices, err := w.notices(ctx, setN)
	if err != nil {
		return err
	}
	changed, err := compare(r.root, rowFiles(&gen, labels))
	if err != nil {
		return err
	}
	p := propose(m, from, to, gen.share, changed, notices)
	err = p.write(out)
	if err == nil {
		_, err = io.WriteString(log, p.log(m, from, to, gen.share))
	}
	return err
}

func utcDate() string { return time.Now().UTC().Format(time.DateOnly) }

func checkAbsent(dir string) error {
	_, err := os.Lstat(dir)
	switch {
	case err == nil:
		return fmt.Errorf("%s exists", dir)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return nil
}

func heads(ctx context.Context, m *manifest, up *upstream) (map[string]string, error) {
	to := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		head, err := up.head(ctx, u.Repo, u.Branch)
		if err != nil {
			return nil, err
		}
		to[name] = head
	}
	return to, nil
}

// rowFiles are the files of the arrapi row in cplieger/ci's
// scripts/community_data_refresh.py, which refuses a proposal naming any
// other path.
func rowFiles(gen *outputs, labels []byte) []namedFile {
	return []namedFile{
		{generated, gen.gen},
		{upstreamFile, gen.upstream},
		{fixturesFile, gen.fixtures},
		{labelsFile, labels},
	}
}

// regolden re-records labels.json in a copy of the module holding gen, since
// TestGoldenLabels reads the regenerated table as compiled. The copy's old
// labels.json is deleted first, so a golden run that records nothing fails
// instead of handing back the committed labels.
func (r *refreshRun) regolden(ctx context.Context, gen *outputs) ([]byte, error) {
	stage, err := os.MkdirTemp("", "arrapi-refresh-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	return r.recordIn(ctx, stage, gen)
}

// recordIn re-records labels.json in stage, a copy of the module holding gen.
func (r *refreshRun) recordIn(ctx context.Context, stage string, gen *outputs) ([]byte, error) {
	if err := copyModule(r.root, stage); err != nil {
		return nil, err
	}
	if err := gen.write(ctx, stage); err != nil {
		return nil, err
	}
	labels := rootPath(stage, labelsFile)
	if err := os.Remove(labels); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := r.golden(ctx, stage); err != nil {
		return nil, fmt.Errorf("re-record %s: %w", labelsFile, err)
	}
	b, err := os.ReadFile(labels)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("re-record %s: the golden run wrote none", labelsFile)
	}
	return b, err
}

// copyModule copies root's directories and regular files to dst, leaving
// out .git and dst itself.
func copyModule(root, dst string) error {
	src, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	self := ""
	if rel, err := filepath.Rel(root, dst); err == nil && filepath.IsLocal(rel) {
		self = filepath.ToSlash(rel)
	}
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		switch {
		case walkErr != nil:
			return walkErr
		case d.Name() == ".git" || p == self:
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case p == ".":
			return nil
		case d.IsDir():
			return out.MkdirAll(p, 0o750)
		case !d.Type().IsRegular():
			return nil
		}
		b, err := src.ReadFile(p)
		if err != nil {
			return err
		}
		return out.WriteFile(p, b, 0o600)
	})
}

// goldenDirective is go generate's -run pattern for releasename/upstream's
// doc.go directive that re-records labels.json; go generate exits 0 when
// no directive matches.
const goldenDirective = "TestGoldenLabels"

// recordLabels runs the generate directive goldenDirective selects.
func recordLabels(ctx context.Context, module string) error {
	cmd := exec.CommandContext(ctx, "go", "generate", "-run", goldenDirective, "./"+upstreamDir+"/")
	cmd.Dir = module
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// changedFile is a regenerated file that differs from the committed one;
// moved is whether it differs in more than the generated table's import
// record.
type changedFile struct {
	namedFile
	moved bool
}

// compare returns the regenerated files that differ from the committed ones.
func compare(root string, regenerated []namedFile) ([]changedFile, error) {
	var changed []changedFile
	for _, f := range regenerated {
		committed, err := os.ReadFile(rootPath(root, f.name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if bytes.Equal(f.data, committed) {
			continue
		}
		moved := true
		if f.name == generated {
			moved = !bytes.Equal(stripRecord(f.data), stripRecord(committed))
		}
		changed = append(changed, changedFile{f, moved})
	}
	return changed, nil
}

// propose proposes the changed files when an import or test case moved, and
// when only the recorded commits moved but notices a merge retires are
// listed, since merging the recorded commits is what retires them.
func propose(m *manifest, from, to map[string]string, share string, changed []changedFile, notices []notice) *proposal {
	p := &proposal{notices: notices}
	moved := slices.ContainsFunc(changed, func(f changedFile) bool { return f.moved })
	if len(changed) == 0 || !moved && !slices.ContainsFunc(notices, func(n notice) bool { return !n.regenerate }) {
		return p
	}
	for _, f := range changed {
		p.changes = append(p.changes, f.namedFile)
	}
	switch {
	case slices.ContainsFunc(changed, func(f changedFile) bool { return f.moved && f.name == generated }):
		p.title = "feat: update the release-name patterns from upstream"
	case moved:
		p.title = "test: update the upstream release-name test cases"
	default:
		p.title = "chore: record the upstream commits the release-name notices were read at"
	}
	p.body = prBody(m, from, to, share, p.changes, moved, notices)
	return p
}

func prBody(m *manifest, from, to map[string]string, share string, changed []namedFile, moved bool, notices []notice) string {
	var b strings.Builder
	b.WriteString("Regenerates the release-name patterns at the newest upstream commits. `patterns_gen.go` records the commits it was imported at, and `go generate ./releasename/upstream` regenerates every file at them.\n\n")
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		if from[name] == to[name] {
			fmt.Fprintf(&b, "- %s `%s` is still at `%s`.\n", u.Repo, u.Branch, from[name])
			continue
		}
		fmt.Fprintf(&b, "- %s `%s` moved from `%s` to `%s`: https://github.com/%s/compare/%s...%s\n", u.Repo, u.Branch, from[name], to[name], u.Repo, from[name], to[name])
	}
	if !moved {
		b.WriteString("\nOnly the recorded commits change: no imported pattern or upstream test case differs.\n")
	} else {
		b.WriteString("\nTwo upstream quality tests build their names with `string.Format` and are not read: check by hand the display names `parsing_our_own_quality_enum_name` formats and the separators `should_parse_quality_from_other_source` swaps in.\n")
	}
	names := make([]string, len(changed))
	for i, f := range changed {
		names[i] = "`" + path.Base(f.name) + "`"
	}
	fmt.Fprintf(&b, "\nChanged: %s. %s.\n", strings.Join(names, ", "), strings.TrimPrefix(share, "release-patterns: "))
	sets := 0
	for i := range notices {
		if notices[i].regenerate {
			sets++
		}
	}
	switch retired := len(notices) - sets; {
	case retired == 1:
		b.WriteString("\n1 notice lists an upstream change outside the import, as a `community-data` issue. Merging records the commits above, which closes that issue, so review it first.\n")
	case retired > 1:
		fmt.Fprintf(&b, "\n%d notices list upstream changes outside the import, one `community-data` issue each. Merging records the commits above, which closes those issues, so review them first.\n", retired)
	}
	switch {
	case sets == 1:
		b.WriteString("\n1 notice asks for an episode set to be regenerated. Merging this does not close it: the regeneration does.\n")
	case sets > 1:
		fmt.Fprintf(&b, "\n%d notices ask for episode sets to be regenerated. Merging this does not close them: the regenerations do.\n", sets)
	}
	return b.String()
}

func noticeCount(n int) string {
	if n == 1 {
		return "1 notice"
	}
	return fmt.Sprintf("%d notices", n)
}

func (p *proposal) write(dir string) error {
	paths := make([]string, 0, len(p.changes))
	for _, f := range p.changes {
		paths = append(paths, f.name)
	}
	manifest, err := json.Marshal(struct {
		Changes []string `json:"changes"`
	}{paths})
	if err != nil {
		return err
	}
	notices, err := indentJSON(p.notices)
	if err != nil {
		return err
	}
	if len(notices) > maxNoticeBytes {
		return fmt.Errorf("notices.json is %d bytes, over %d", len(notices), maxNoticeBytes)
	}
	return publish(dir, func(stage string) error {
		if err := p.writeChanges(stage); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, "proposal.json"), append(manifest, '\n'), 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(stage, "notices.json"), notices, 0o600)
	})
}

// publish runs write on a new directory beside dir and renames it to dir,
// which checkAbsent found absent, so dir holds a whole proposal or nothing.
func publish(dir string, write func(stage string) error) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".proposal-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := write(stage); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

// writeChanges writes files/, and the title and body when a file changed.
func (p *proposal) writeChanges(dir string) error {
	for _, f := range p.changes {
		dest := filepath.Join(dir, "files", filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(dest, f.data, 0o600); err != nil {
			return err
		}
	}
	if len(p.changes) == 0 {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, "title"), []byte(p.title+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "body.md"), []byte(p.body), 0o600)
}

func (p *proposal) log(m *manifest, from, to map[string]string, share string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		if from[name] == to[name] {
			fmt.Fprintf(&b, "%s: %s is still at %s\n", u.Repo, u.Branch, from[name])
		} else {
			fmt.Fprintf(&b, "%s: %s moved from %s to %s\n", u.Repo, u.Branch, from[name], to[name])
		}
	}
	b.WriteString(share + "\n")
	for _, f := range p.changes {
		b.WriteString("changed " + f.name + "\n")
	}
	if len(p.changes) == 0 {
		b.WriteString("no change proposed\n")
	}
	b.WriteString(noticeCount(len(p.notices)) + "\n")
	return b.String()
}
