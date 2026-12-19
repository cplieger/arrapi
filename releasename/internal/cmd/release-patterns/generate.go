package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
)

// generator holds one run's inputs and what it has produced so far.
type generator struct {
	m         *manifest
	up        *upstream
	commits   map[string]string // upstream name -> the commit imported
	date      string            // the import's date, as the header records it
	sources   map[string]bool
	codecs    map[string]bool
	overrides map[string]string // override name -> upstream pattern sha256
	used      map[string]bool   // override names an entry uses
	enums     map[string]map[int]string
	share     map[string]string // unique upstream pattern -> how it is imported
	originals map[string]original
	fixtures  map[string]fixtureFile
	refusals  []refusal
	symbols   []genSymbol
	formats   []genFormat
}

// original is one upstream pattern as the arr compiles it, which
// releasename/upstream's oracle test runs under regexp2.
type original struct {
	Pattern     string   `json:"pattern"`
	Replacement string   `json:"replacement,omitempty"`
	Spec        string   `json:"spec,omitempty"`
	Options     []string `json:"options"`
}

type genSymbol struct {
	decl        *symbolDecl
	rule        string
	pattern     string
	ported      string // the hand port's upstream sha256
	replacement string
	values      []string
	members     []string
	options     netregex.Options
}

type genFormat struct {
	decl  *formatDecl
	file  *formatFile
	kind  string // episode or movie
	specs []genSpec
}

type genSpec struct {
	kind    string
	rule    string
	pattern string
	sources []string
	spec    cfSpec
}

func (g *generator) refuse(r *refusal) bool {
	if r == nil {
		return false
	}
	g.refusals = append(g.refusals, *r)
	return true
}

// build runs every check at commits, an upstream name to commit map, and
// returns the files to write, or the refusals.
func build(ctx context.Context, root string, m *manifest, up *upstream, commits map[string]string, date string) (outputs, []refusal, error) {
	g := &generator{m: m, up: up, commits: commits, date: date, enums: map[string]map[int]string{}, share: map[string]string{}, originals: map[string]original{}, fixtures: map[string]fixtureFile{}, used: map[string]bool{}}
	var err error
	if g.sources, err = readConstNames(rootPath(root, typesFile), "Source"); err != nil {
		return outputs{}, nil, err
	}
	if g.codecs, err = readConstNames(rootPath(root, typesFile), "Codec"); err != nil {
		return outputs{}, nil, err
	}
	if g.overrides, err = readOverrides(rootPath(root, overrideFile)); err != nil {
		return outputs{}, nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		g.refuse(g.license(ctx, name))
	}
	for i := range m.Symbols {
		g.symbol(ctx, &m.Symbols[i])
	}
	for i := range m.CustomFormats {
		g.format(ctx, &m.CustomFormats[i])
	}
	for i := range m.Fixtures {
		g.fixture(ctx, &m.Fixtures[i])
	}
	if len(g.refusals) == 0 {
		g.refusals = unusedOverrides(g.overrides, g.used)
	}
	if len(g.refusals) > 0 {
		return outputs{}, g.refusals, nil
	}
	return g.outputs()
}

// buildAll is build with the refusals as one error naming each.
func buildAll(ctx context.Context, root string, m *manifest, up *upstream, commits map[string]string, date string) (outputs, error) {
	out, refusals, err := build(ctx, root, m, up, commits, date)
	if err != nil {
		return outputs{}, err
	}
	if len(refusals) > 0 {
		lines := make([]string, len(refusals))
		for i, r := range refusals {
			lines[i] = "refused " + r.String()
		}
		return outputs{}, fmt.Errorf("%s\n%d refusals; nothing written", strings.Join(lines, "\n"), len(refusals))
	}
	return out, nil
}

func (g *generator) outputs() (outputs, []refusal, error) {
	gen, err := g.emit()
	if err != nil {
		return outputs{}, nil, err
	}
	snapshot, err := indentJSON(g.originals)
	if err != nil {
		return outputs{}, nil, err
	}
	fixtures, err := fixturesJSON(g.fixtures)
	if err != nil {
		return outputs{}, nil, err
	}
	return outputs{gen: gen, upstream: snapshot, fixtures: fixtures, share: g.shareLine()}, nil, nil
}

func indentJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return b.Bytes(), err
}

func (g *generator) ref(upstreamName string) (repo, commit string) {
	return g.m.Upstreams[upstreamName].Repo, g.commits[upstreamName]
}

// license refuses an upstream whose licence file at the imported commit is
// not the one the manifest records: a grant change needs a hand update of the
// headers, sidecars and notices first.
func (g *generator) license(ctx context.Context, name string) *refusal {
	l := g.m.Upstreams[name].License
	repo, commit := g.ref(name)
	b, err := g.up.file(ctx, repo, commit, l.Path)
	if err != nil {
		return &refusal{id: "license/" + name, reason: err.Error()}
	}
	if sum := patternSHA256(string(b)); sum != l.SHA256 {
		return &refusal{id: "license/" + name, reason: fmt.Sprintf("%s at %s has sha256 %s, not the manifest's %s: update the headers, sidecars and notices by hand, then the manifest", l.Path, commit, sum, l.SHA256)}
	}
	return nil
}

func (g *generator) symbol(ctx context.Context, s *symbolDecl) {
	repo, commit := g.ref(s.Upstream)
	src, err := g.up.file(ctx, repo, commit, s.Path)
	if err != nil {
		g.refuse(&refusal{id: s.ID, reason: err.Error()})
		return
	}
	cs, err := extractSymbol(src, s)
	if err != nil {
		g.refuse(&refusal{id: s.ID, reason: fmt.Sprintf("%s %s: %v", s.Path, s.qualified(), err)})
		return
	}
	gs := genSymbol{decl: s}
	switch s.Kind {
	case kindList:
		gs.rule, gs.values = "data", cs.values
	case kindEnum:
		if !g.enum(s, &cs, &gs) {
			return
		}
	default:
		if !g.regex(s, &cs, &gs) {
			return
		}
	}
	g.symbols = append(g.symbols, gs)
}

func (g *generator) enum(s *symbolDecl, cs *csSymbol, gs *genSymbol) bool {
	if g.refuse(checkMembers(s.ID, cs.members, s.Members)) {
		return false
	}
	byValue := map[int]string{}
	for _, mem := range cs.members {
		byValue[mem.value] = mem.name
		gs.members = append(gs.members, mem.name+"="+strconv.Itoa(mem.value))
		g.checkSources(s.ID, s.Members[mem.name])
	}
	g.enums[strings.TrimPrefix(s.ID, sourceEnumPrefix)] = byValue
	gs.rule = "data"
	return true
}

func (g *generator) checkSources(id string, names []string) {
	for _, n := range names {
		if !g.sources[n] {
			g.refuse(&refusal{id: id, reason: fmt.Sprintf("%q is not a releasename.Source", n)})
		}
	}
}

func (g *generator) regex(s *symbolDecl, cs *csSymbol, gs *genSymbol) bool {
	opts, r := checkOptions(s.ID, s.Options, cs.options)
	if g.refuse(r) {
		return false
	}
	// Parse clamps a name before its cleanups, which stay within the clamp
	// only while each replacement removes what it matches.
	if cs.replacement != "" {
		g.refuse(&refusal{id: s.ID, reason: fmt.Sprintf("replacement %q is not empty: Parse runs each cleanup only as a removal", cs.replacement)})
		return false
	}
	gs.options, gs.replacement = opts, cs.replacement
	g.originals[s.ID] = original{Pattern: cs.pattern, Options: slices.Sorted(slices.Values(s.Options)), Replacement: cs.replacement}
	if s.Override != "" {
		g.used[s.Override] = true
		if g.refuse(checkOverride(s.ID, s.Override, cs.pattern, g.overrides)) {
			return false
		}
		gs.ported, gs.rule = g.overrides[s.Override], "override "+s.Override
		g.share[cs.pattern] = gs.rule
		return true
	}
	if cs.pattern == "" {
		g.refuse(&refusal{id: s.ID, reason: "the pattern is empty"})
		return false
	}
	re, err := netregex.Compile(cs.pattern, opts)
	if err != nil {
		g.refuse(unsupportedPattern(s.ID, cs.pattern, err))
		return false
	}
	if len(s.Groups) > 0 || len(s.Captures) > 0 {
		g.checkSources(s.ID, slices.Collect(maps.Values(s.Groups)))
		read := append(slices.Collect(maps.Keys(s.Groups)), s.Captures...)
		if g.refuse(checkGroups(s.ID, re, read)) {
			return false
		}
	}
	gs.pattern, gs.rule = cs.pattern, asPublished
	g.share[cs.pattern] = gs.rule
	return true
}

// asPublished is the rule of a pattern the executor runs as upstream wrote it.
const asPublished = "as published"

func unsupportedPattern(id, pattern string, err error) *refusal {
	if u, ok := errors.AsType[*netregex.UnsupportedError](err); ok {
		return &refusal{id: id, reason: fmt.Sprintf("pattern %q: the executor does not run %s: add an override", pattern, u.Construct)}
	}
	return &refusal{id: id, reason: fmt.Sprintf("pattern %q: %v: add an override", pattern, err)}
}

// specKinds are the TRaSH specification implementations the import reads.
var specKinds = map[string]string{
	"ReleaseTitleSpecification": "title",
	"ReleaseGroupSpecification": "group",
	"SourceSpecification":       "source",
}

func (g *generator) format(ctx context.Context, f *formatDecl) {
	for _, upstream := range slices.Sorted(maps.Keys(f.Files)) {
		file := f.Files[upstream]
		repo, commit := g.ref(upstreamTrash)
		cf, r := fetchFormat(ctx, g.up, repo, commit, f.ID, &file)
		if g.refuse(r) {
			continue
		}
		gf := genFormat{decl: f, kind: g.m.formatKind(upstream), file: &file}
		ok := g.formatSpecs(&gf, cf.Specifications)
		if f.Codec != "" && !g.codecs[f.Codec] {
			ok = !g.refuse(&refusal{id: f.ID, reason: fmt.Sprintf("%q is not a releasename.Codec", f.Codec)}) && ok
		}
		if ok {
			g.formats = append(g.formats, gf)
		}
	}
}

// formatSpecs reads a format file's specs into gf: every spec of a streaming
// format, a codec family's one family spec. A spec is keyed by its position
// among the specs emitted, which is where upstream's oracle finds it.
func (g *generator) formatSpecs(gf *genFormat, specs []cfSpec) bool {
	ok := true
	for i := range specs {
		s := &specs[i]
		id := specKey(gf.decl.ID, gf.kind, len(gf.specs))
		if gf.decl.Codec != "" {
			if s.Name != gf.file.Family {
				ok = !g.refuse(checkPolicy(id, s, gf.file.Policy)) && ok
				continue
			}
			ok = !g.refuse(checkFamily(id, s)) && ok
		}
		gsp, good := g.spec(id, s)
		ok = ok && good
		gf.specs = append(gf.specs, gsp)
	}
	return ok
}

func checkFamily(id string, s *cfSpec) *refusal {
	var pattern string
	if s.Implementation != "ReleaseTitleSpecification" || s.Negate || !s.Required || json.Unmarshal(s.Value, &pattern) != nil || pattern == "" {
		return &refusal{id: id, reason: fmt.Sprintf("spec %s: a codec family is a required, positive ReleaseTitle pattern", s.Name)}
	}
	return nil
}

// checkPolicy refuses a policy spec whose implementation or negation is not
// the one the manifest records, so a changed condition is reviewed.
func checkPolicy(id string, s *cfSpec, policy []policySpec) *refusal {
	for _, p := range policy {
		if p.Spec == s.Name && p.Implementation == s.Implementation && p.Negate == s.Negate {
			return nil
		}
	}
	return &refusal{id: id, reason: fmt.Sprintf("spec %s: %s, negate %t, is not the policy the manifest records", s.Name, s.Implementation, s.Negate)}
}

// spec reads one specification; id is its specKey.
func (g *generator) spec(id string, spec *cfSpec) (genSpec, bool) {
	kind := strings.Fields(id)[1]
	gs := genSpec{spec: *spec, kind: specKinds[spec.Implementation]}
	switch gs.kind {
	case "":
		return gs, !g.refuse(&refusal{id: id, reason: fmt.Sprintf("spec %s: %s is not read", spec.Name, spec.Implementation)})
	case "source":
		member, r := sourceValue(id, spec, g.enums[kind])
		if g.refuse(r) {
			return gs, false
		}
		gs.rule, gs.sources = "data "+member, g.m.sourceEnum(kind).Members[member]
		if len(gs.sources) == 0 {
			return gs, !g.refuse(&refusal{id: id, reason: fmt.Sprintf("spec %s: a Source condition on %s is not read: remux is read apart from the source", spec.Name, member)})
		}
		return gs, true
	}
	var pattern string
	if err := json.Unmarshal(spec.Value, &pattern); err != nil {
		return gs, !g.refuse(&refusal{id: id, reason: fmt.Sprintf("spec %s: value is not a string", spec.Name)})
	}
	g.originals[id] = original{Pattern: pattern, Options: []string{"IgnoreCase"}, Spec: spec.Name}
	if _, err := netregex.Compile(pattern, netregex.Options{IgnoreCase: true}); err != nil {
		return gs, !g.refuse(unsupportedPattern(id+" ("+spec.Name+")", pattern, err))
	}
	gs.pattern, gs.rule = pattern, asPublished
	g.share[pattern] = gs.rule
	return gs, true
}

// specKey names a specification by its format, kind and upstream position,
// as testdata/upstream.json keys it.
func specKey(id, kind string, i int) string { return id + " " + kind + " " + strconv.Itoa(i) }

// shareLine reports how many unique upstream patterns import as published.
func (g *generator) shareLine() string {
	published := 0
	for _, rule := range g.share {
		if rule == asPublished {
			published++
		}
	}
	return fmt.Sprintf("release-patterns: %d of %d unique patterns import as published", published, len(g.share))
}
