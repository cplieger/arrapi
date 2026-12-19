// Command release-patterns imports the arr and TRaSH patterns
// releasename/upstream parses with, as patterns.manifest.json declares them,
// reading the arrapi checkout at -root. It refuses an upstream whose licence
// file differs from the one the manifest records.
//
// generate imports at the commits patterns_gen.go records and rewrites the
// table and its testdata snapshots only when every check passes (go generate
// ./releasename/upstream):
//
//	release-patterns generate -root dir
//
// refresh imports at each upstream branch's head and writes cplieger/ci's
// community data refresh proposal to -out, which must not exist:
//
//	release-patterns refresh -root dir -out dir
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
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/cplieger/forgeapi/v3"
	"github.com/cplieger/go/filesafe"
)

// The files the tool reads and writes, by slash path under -root.
const (
	manifestFile = "releasename/internal/cmd/release-patterns/patterns.manifest.json"
	typesFile    = "releasename/releasename.go"
	upstreamDir  = "releasename/upstream"
	overrideFile = upstreamDir + "/overrides.go"
	generated    = upstreamDir + "/patterns_gen.go"
	upstreamFile = upstreamDir + "/testdata/upstream.json"
	fixturesFile = upstreamDir + "/testdata/golden/fixtures.json"
	labelsFile   = upstreamDir + "/testdata/golden/labels.json"
)

// rootPath is name's path under root.
func rootPath(root, name string) string { return filepath.Join(root, filepath.FromSlash(name)) }

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `usage: release-patterns generate -root dir
       release-patterns refresh -root dir -out dir`

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "generate":
			return runGenerate(ctx, args[1:], stdout, stderr)
		case "refresh":
			return runRefresh(ctx, args[1:], stdout, stderr)
		}
	}
	fmt.Fprintln(stderr, usage)
	return 2
}

func runGenerate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", "", "the arrapi checkout's root")
	raw := flags.String("raw", defaultRawBase, "base URL of raw upstream files")
	api := flags.String("api", defaultAPIBase, "base URL of the GitHub REST API")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *root == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err := generate(ctx, *root, newUpstream(*raw, *api, ""), stdout); err != nil {
		fmt.Fprintln(stderr, "release-patterns:", err)
		return 1
	}
	return 0
}

func generate(ctx context.Context, root string, up *upstream, stdout io.Writer) error {
	m, err := loadManifest(rootPath(root, manifestFile))
	if err != nil {
		return err
	}
	commits, date, err := readRecorded(rootPath(root, generated), m)
	if err != nil {
		return err
	}
	out, err := buildAll(ctx, root, m, up, commits, date)
	if err != nil {
		return err
	}
	err = out.write(ctx, root)
	if err == nil {
		_, err = fmt.Fprintln(stdout, out.share)
	}
	return err
}

// outputs is what one successful run writes.
type outputs struct {
	share                   string
	gen, upstream, fixtures []byte
}

// files are the outputs by slash path under the root, the generated table
// last.
func (o *outputs) files() []namedFile {
	return []namedFile{{upstreamFile, o.upstream}, {fixturesFile, o.fixtures}, {generated, o.gen}}
}

type namedFile struct {
	name string
	data []byte
}

// write puts the generated table last, so a run failing between writes
// leaves the old table beside new snapshots; re-running go generate and
// diffing the package catches it.
func (o *outputs) write(ctx context.Context, root string) error {
	for _, f := range o.files() {
		target, err := filepath.Abs(rootPath(root, f.name))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		if _, err := filesafe.WriteFile(ctx, target, f.data, filesafe.WithMode(0o644)); err != nil {
			return err
		}
	}
	return nil
}

// manifest is patterns.manifest.json: the only declaration of an import.
type manifest struct {
	Upstreams     map[string]upstreamDecl `json:"upstreams"`
	Symbols       []symbolDecl            `json:"symbols"`
	CustomFormats []formatDecl            `json:"custom_formats"`
	Fixtures      []fixtureDecl           `json:"fixtures"`
	Watch         watchDecl               `json:"watch"`
	Version       int                     `json:"version"`
}

// watchDecl routes unimported TRaSH stems: one matching a class's stems
// goes to that class's digest notice, any other is a candidate of its own.
type watchDecl struct {
	Classes []classDecl `json:"classes"`
}

// classDecl is one out-of-model class. Stems are path.Match patterns; the
// first class matching a stem takes it.
type classDecl struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Reason string   `json:"reason"`
	Stems  []string `json:"stems"`
}

// upstreamDecl is one upstream repository; refresh imports at Branch's head.
type upstreamDecl struct {
	License licenseDecl `json:"license"`
	Repo    string      `json:"repo"`
	Branch  string      `json:"branch"`
}

// licenseDecl is an upstream's licence file and its sha256, which the
// headers, sidecars and notices of the imported files were written for.
type licenseDecl struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// symbolDecl is one imported C# symbol. Owner is the path of the namespace
// and types that declare it, as cslex.Member spells it (global:: for the
// global namespace). Groups maps a source pattern's named groups to Source
// names, Captures lists other groups the parser reads, and Members maps an
// enum's members to the Sources they stand for.
type symbolDecl struct {
	Groups   map[string]string   `json:"groups,omitempty"`
	Members  map[string][]string `json:"members,omitempty"`
	ID       string              `json:"id"`
	Upstream string              `json:"upstream"`
	Path     string              `json:"path"`
	Owner    string              `json:"owner"`
	Symbol   string              `json:"symbol"`
	Kind     string              `json:"kind"`
	Override string              `json:"override,omitempty"`
	Options  []string            `json:"options,omitempty"`
	Captures []string            `json:"captures,omitempty"`
}

type formatDecl struct {
	Files map[string]formatFile `json:"files"`
	ID    string                `json:"id"`
	Label string                `json:"label,omitempty"`
	// Codec, a releasename.Codec constant, makes the row a codec family
	// instead of a streaming format with a Label.
	Codec string `json:"codec,omitempty"`
}

// formatFile is one upstream's file of a custom format. A codec family's
// file names the one spec it reads (Family) and records every other spec's
// role (Policy), which is checked and never read.
type formatFile struct {
	Path    string       `json:"path"`
	TrashID string       `json:"trash_id"`
	Family  string       `json:"family,omitempty"`
	Specs   []string     `json:"specs"`
	Policy  []policySpec `json:"policy,omitempty"`
}

// policySpec is a codec family file's spec that is TRaSH's scoring policy.
type policySpec struct {
	Spec           string `json:"spec"`
	Implementation string `json:"implementation"`
	Negate         bool   `json:"negate"`
}

func loadManifest(name string) (*manifest, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if m.Version != 1 {
		return nil, fmt.Errorf("%s: version %d, want 1", name, m.Version)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &m, nil
}

func (m *manifest) validate() error {
	if err := m.validateUpstreams(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range m.Symbols {
		if err := m.validateSymbol(&m.Symbols[i], seen); err != nil {
			return err
		}
	}
	for i := range m.CustomFormats {
		if err := m.validateFormat(&m.CustomFormats[i], seen); err != nil {
			return err
		}
	}
	if err := m.validateFixtures(); err != nil {
		return err
	}
	return m.validateWatch()
}

func (m *manifest) validateFormat(f *formatDecl, seen map[string]bool) error {
	if seen[f.ID] {
		return fmt.Errorf("duplicate id %s", f.ID)
	}
	seen[f.ID] = true
	if (f.Label == "") == (f.Codec == "") {
		return fmt.Errorf("format %s: a label or a codec, exactly one", f.ID)
	}
	for upstream, file := range f.Files {
		if err := checkRepoPath(file.Path); err != nil {
			return fmt.Errorf("format %s: %w", f.ID, err)
		}
		if m.formatKind(upstream) == "" {
			return fmt.Errorf("format %s has no source-enum/episode or source-enum/movie symbol from %q", f.ID, upstream)
		}
		if err := checkRoles(f, &file); err != nil {
			return fmt.Errorf("format %s %s: %w", f.ID, upstream, err)
		}
	}
	return nil
}

// checkRoles holds a codec family's file to one family spec and a policy
// role for every other spec, and a streaming format's file to neither.
func checkRoles(f *formatDecl, file *formatFile) error {
	if f.Codec == "" {
		if file.Family != "" || len(file.Policy) > 0 {
			return errors.New("a family or policy on a streaming format")
		}
		return nil
	}
	roles := []string{file.Family}
	for _, p := range file.Policy {
		roles = append(roles, p.Spec)
	}
	roles, specs := slices.Sorted(slices.Values(roles)), slices.Sorted(slices.Values(file.Specs))
	if slices.Contains(roles, "") || len(slices.Compact(slices.Clone(roles))) != len(roles) || !slices.Equal(roles, specs) {
		return errors.New("the family and policy specs must be the specs, once each")
	}
	return nil
}

// validateUpstreams refuses two names for one repository, since
// patterns_gen.go's header records each commit by repository.
func (m *manifest) validateUpstreams() error {
	if _, ok := m.Upstreams[upstreamTrash]; !ok {
		return fmt.Errorf("no %s upstream, which the custom formats are read from", upstreamTrash)
	}
	repos := map[string]string{}
	for name, u := range m.Upstreams {
		if !watchKeyRE.MatchString(name) {
			return fmt.Errorf("upstream %q: a name is of [a-z0-9-]", name)
		}
		if err := forgeapi.ValidateSelector(forgeapi.FamilyGitHub, u.Repo); err != nil {
			return fmt.Errorf("upstream %s: repo %q: %w", name, u.Repo, err)
		}
		if err := forgeapi.ValidateRef(u.Branch); err != nil {
			return fmt.Errorf("upstream %s: branch %q: %w", name, u.Branch, err)
		}
		if u.License.Path == "" || !sha256Hex.MatchString(u.License.SHA256) {
			return fmt.Errorf("upstream %s: needs a license path and its 64-hex sha256", name)
		}
		if err := checkRepoPath(u.License.Path); err != nil {
			return fmt.Errorf("upstream %s: license: %w", name, err)
		}
		if prev, ok := repos[u.Repo]; ok {
			return fmt.Errorf("upstreams %s and %s both name %s", prev, name, u.Repo)
		}
		repos[u.Repo] = name
	}
	return nil
}

func (m *manifest) validateWatch() error {
	seen := map[string]bool{}
	for i := range m.Watch.Classes {
		c := &m.Watch.Classes[i]
		if seen[c.Key] {
			return fmt.Errorf("watch class %s: duplicate key", c.Key)
		}
		seen[c.Key] = true
		if err := c.validate(); err != nil {
			return err
		}
	}
	files := map[string]string{}
	for _, f := range m.logicFiles() {
		k := logicKey(f.upstream, f.path)
		if prev, ok := files[k]; ok && prev != f.path {
			return fmt.Errorf("watch: %s and %s share the notice key %s", prev, f.path, k)
		}
		files[k] = f.path
	}
	return nil
}

func (m *manifest) validateFixtures() error {
	seen := map[string]bool{}
	for _, f := range m.Fixtures {
		if seen[f.ID] {
			return fmt.Errorf("duplicate fixture %s", f.ID)
		}
		seen[f.ID] = true
		if _, ok := m.Upstreams[f.Upstream]; !ok {
			return fmt.Errorf("fixture %s: unknown upstream %q", f.ID, f.Upstream)
		}
		if err := checkRepoPath(f.Path); err != nil {
			return fmt.Errorf("fixture %s: %w", f.ID, err)
		}
	}
	return nil
}

func (c *classDecl) validate() error {
	if !watchKeyRE.MatchString(c.Key) {
		return fmt.Errorf("watch class %q: a key is of [a-z0-9-]", c.Key)
	}
	if c.Title == "" || c.Reason == "" || len(c.Stems) == 0 {
		return fmt.Errorf("watch class %s: needs a title, a reason and stems", c.Key)
	}
	for _, p := range c.Stems {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("watch class %s: stem %q: %w", c.Key, p, err)
		}
	}
	return nil
}

// qualified is the symbol with its owner path, in the manifest's notation.
func (s *symbolDecl) qualified() string {
	if s.Owner == globalOwner {
		return globalOwner + s.Symbol
	}
	return s.Owner + "." + s.Symbol
}

func (m *manifest) validateSymbol(s *symbolDecl, seen map[string]bool) error {
	if seen[s.ID] {
		return fmt.Errorf("duplicate id %s", s.ID)
	}
	seen[s.ID] = true
	if _, ok := m.Upstreams[s.Upstream]; !ok {
		return fmt.Errorf("%s: unknown upstream %q", s.ID, s.Upstream)
	}
	if _, ok := declTypes[s.Kind]; !ok {
		return fmt.Errorf("%s: unknown kind %q", s.ID, s.Kind)
	}
	if err := checkRepoPath(s.Path); err != nil {
		return fmt.Errorf("%s: %w", s.ID, err)
	}
	if s.Owner == "" {
		return fmt.Errorf("%s: no owner", s.ID)
	}
	if s.Override != "" && len(s.Groups)+len(s.Captures) > 0 {
		return fmt.Errorf("%s: an override's groups are pinned by its hash, not declared", s.ID)
	}
	if s.Override != "" && s.Kind == kindReplace {
		return fmt.Errorf("%s: a cleanup has no override: Parse runs it as published", s.ID)
	}
	return nil
}

// formatKind is the media kind, episode or movie, whose grammar a format
// file from upstream belongs to: the kind of that upstream's source enum.
// It is "" when the upstream has none.
func (m *manifest) formatKind(upstream string) string {
	for i := range m.Symbols {
		if s := &m.Symbols[i]; s.Kind == kindEnum && s.Upstream == upstream {
			if k := strings.TrimPrefix(s.ID, sourceEnumPrefix); k == "episode" || k == "movie" {
				return k
			}
		}
	}
	return ""
}

// sourceEnum is kind's source enum symbol.
func (m *manifest) sourceEnum(kind string) *symbolDecl {
	for i := range m.Symbols {
		if s := &m.Symbols[i]; s.ID == sourceEnumPrefix+kind {
			return s
		}
	}
	return nil
}

const sourceEnumPrefix = "source-enum/"

// checkRepoPath refuses a path that is not a clean slash path to a file in
// the repository, with no control character, since it becomes the path of
// an upstream URL and a line of the generated table's comments.
func checkRepoPath(p string) error {
	if p == "." || !fs.ValidPath(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return fmt.Errorf("path %q is not a clean slash path to a file in the repository", p)
	}
	return nil
}
