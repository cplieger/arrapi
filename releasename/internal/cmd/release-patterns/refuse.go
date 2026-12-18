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
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
	"github.com/cplieger/go/textsafe"
)

// refusal is one reason generate writes nothing.
type refusal struct {
	id     string
	reason string
}

// String is the refusal as one line: a reason can quote upstream text, and a
// line break in it would start a line of its own, which a CI runner reads
// as a workflow command.
func (r refusal) String() string { return textsafe.SanitizeSingleLine(r.id + ": " + r.reason) }

var (
	commitHex = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func patternSHA256(pattern string) string {
	sum := sha256.Sum256([]byte(pattern))
	return hex.EncodeToString(sum[:])
}

// checkOverride checks a declared override was written from this upstream
// text, so an upstream edit fails here instead of keeping a stale hand port.
func checkOverride(id, name, pattern string, overrides map[string]string) *refusal {
	have, ok := overrides[name]
	if !ok {
		return &refusal{id: id, reason: "no override " + name + " in " + overrideFile}
	}
	if sum := patternSHA256(pattern); have != sum {
		return &refusal{id: id, reason: fmt.Sprintf("the upstream pattern changed (sha256 %s): update override %s", sum, name)}
	}
	return nil
}

// unusedOverrides refuses an override no manifest entry names: its upstream
// text left the import, so the port is dead.
func unusedOverrides(overrides map[string]string, used map[string]bool) []refusal {
	var out []refusal
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		if !used[name] {
			out = append(out, refusal{id: name, reason: "serves no manifest entry: delete it from " + overrideFile})
		}
	}
	return out
}

// knownOptions maps the RegexOptions read to the executor's: Compiled
// changes no match, and the executor folds case invariantly, as
// CultureInvariant asks.
var knownOptions = map[string]func(*netregex.Options){
	"IgnoreCase":              func(o *netregex.Options) { o.IgnoreCase = true },
	"IgnorePatternWhitespace": func(o *netregex.Options) { o.IgnorePatternWhitespace = true },
	"Compiled":                func(*netregex.Options) {},
	"CultureInvariant":        func(*netregex.Options) {},
}

// checkOptions compares the upstream options with the manifest's, which name
// every option but Compiled; any other option (Multiline, Singleline,
// ExplicitCapture, RightToLeft, ECMAScript, NonBacktracking) is refused.
func checkOptions(id string, declared, upstream []string) (netregex.Options, *refusal) {
	var opts netregex.Options
	var got []string
	for _, o := range upstream {
		set, ok := knownOptions[o]
		if !ok {
			return netregex.Options{}, &refusal{id: id, reason: "RegexOptions." + o + " is not supported"}
		}
		set(&opts)
		if o != "Compiled" {
			got = append(got, o)
		}
	}
	slices.Sort(got)
	want := slices.Sorted(slices.Values(declared))
	if !slices.Equal(got, want) {
		return netregex.Options{}, &refusal{id: id, reason: fmt.Sprintf("options changed: upstream %v, manifest %v", got, want)}
	}
	return opts, nil
}

// checkGroups compares the pattern's named groups with the ones the manifest
// reads; a new source group needs a family decision before it is imported.
func checkGroups(id string, re *netregex.Regexp, declared []string) *refusal {
	upstream := slices.Sorted(slices.Values(re.SubexpNames()[1:]))
	want := slices.Sorted(slices.Values(declared))
	if !slices.Equal(upstream, want) {
		return &refusal{id: id, reason: fmt.Sprintf("named groups changed: upstream %v, manifest %v", upstream, want)}
	}
	return nil
}

// cfFile is a TRaSH custom format file, as far as the import reads it.
type cfFile struct {
	TrashID        string
	Specifications []cfSpec
}

// cfSpec is one specification. Value is fields.value as JSON, never null.
type cfSpec struct {
	Name, Implementation string
	Value                json.RawMessage
	Negate, Required     bool
}

// UnmarshalJSON reads every member the import uses by its exact key. The
// standard decoder would read a missing or null member as the zero value,
// a key in another case as the member, and a repeated key as a merge, so
// each of these is refused.
func (f *cfFile) UnmarshalJSON(b []byte) error {
	var specs []json.RawMessage
	m, err := objectMembers(b)
	if err == nil {
		err = member(m, "trash_id", &f.TrashID)
	}
	if err == nil {
		err = member(m, "specifications", &specs)
	}
	if err != nil {
		return err
	}
	f.Specifications = make([]cfSpec, len(specs))
	for i, raw := range specs {
		if f.Specifications[i], err = readSpec(raw); err != nil {
			return fmt.Errorf("specification %d: %w", i, err)
		}
	}
	return nil
}

func readSpec(b []byte) (cfSpec, error) {
	var s cfSpec
	m, err := objectMembers(b)
	if err == nil {
		err = member(m, "name", &s.Name)
	}
	if err != nil {
		return cfSpec{}, err
	}
	var fields json.RawMessage
	for _, f := range []struct {
		v   any
		key string
	}{{&s.Implementation, "implementation"}, {&s.Negate, "negate"}, {&s.Required, "required"}, {&fields, "fields"}} {
		err = member(m, f.key, f.v)
		if err != nil {
			return cfSpec{}, fmt.Errorf("spec %s: %w", s.Name, err)
		}
	}
	fm, err := objectMembers(fields)
	if err == nil {
		err = member(fm, "value", &s.Value)
	}
	if err != nil {
		return cfSpec{}, fmt.Errorf("spec %s: fields: %w", s.Name, err)
	}
	return s, nil
}

// objectMembers reads a JSON object's members by exact key, refusing a key
// that repeats.
func objectMembers(b []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	out := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("key %q repeats", key)
		}
		out[key] = v
	}
	_, err := dec.Token()
	return out, err
}

// member decodes m's member key into v, refusing one missing or null.
func member(m map[string]json.RawMessage, key string, v any) error {
	raw, ok := m[key]
	if !ok || string(raw) == "null" {
		return fmt.Errorf("%s is missing or null", key)
	}
	return json.Unmarshal(raw, v)
}

// fetchFormat reads one listed CF file and checks it is the one the manifest
// declares: the same trash_id and the same spec names.
func fetchFormat(ctx context.Context, up *upstream, repo, ref, id string, f *formatFile) (cfFile, *refusal) {
	b, err := up.file(ctx, repo, ref, f.Path)
	if errors.Is(err, errNotFound) {
		return cfFile{}, &refusal{id: id, reason: missingFormat(ctx, up, repo, ref, f)}
	}
	if err != nil {
		return cfFile{}, &refusal{id: id, reason: err.Error()}
	}
	var cf cfFile
	if err := json.Unmarshal(b, &cf); err != nil {
		return cfFile{}, &refusal{id: id, reason: f.Path + ": " + err.Error()}
	}
	if cf.TrashID != f.TrashID {
		return cfFile{}, &refusal{id: id, reason: fmt.Sprintf("%s: trash_id %s, manifest %s: replaced upstream", f.Path, cf.TrashID, f.TrashID)}
	}
	names := make([]string, len(cf.Specifications))
	for i := range cf.Specifications {
		names[i] = cf.Specifications[i].Name
	}
	slices.Sort(names)
	if want := slices.Sorted(slices.Values(f.Specs)); !slices.Equal(names, want) {
		return cfFile{}, &refusal{id: id, reason: fmt.Sprintf("%s: specs %v, manifest %v: composition changed; review the CF and update the manifest", f.Path, names, want)}
	}
	return cf, nil
}

// missingFormat names a missing CF and, when the same trash_id sits at
// another path of its directory, where it moved.
func missingFormat(ctx context.Context, up *upstream, repo, ref string, f *formatFile) string {
	missing := f.Path + " missing"
	files, err := up.dir(ctx, repo, ref, path.Dir(f.Path))
	if err != nil {
		return missing + " (listing its directory: " + err.Error() + ")"
	}
	for _, p := range files {
		if !strings.HasSuffix(p, ".json") || path.Dir(p) != path.Dir(f.Path) || checkRepoPath(p) != nil {
			continue
		}
		b, err := up.file(ctx, repo, ref, p)
		if err != nil {
			continue
		}
		var cf struct {
			TrashID string `json:"trash_id"`
		}
		if json.Unmarshal(b, &cf) == nil && cf.TrashID == f.TrashID {
			return missing + ": moved to " + p
		}
	}
	return missing
}

// sourceValue reads a SourceSpecification's value, refusing one outside the
// arr's enum.
func sourceValue(id string, s *cfSpec, enum map[int]string) (string, *refusal) {
	var v int
	if err := json.Unmarshal(s.Value, &v); err != nil {
		return "", &refusal{id: id, reason: fmt.Sprintf("spec %s: value %s is not a number", s.Name, s.Value)}
	}
	member, ok := enum[v]
	if !ok {
		return "", &refusal{id: id, reason: fmt.Sprintf("spec %s: Source value %d is outside the arr's enum", s.Name, v)}
	}
	return member, nil
}

// checkMembers compares an enum's members with the manifest's mapping of
// each to releasename sources.
func checkMembers(id string, members []enumMember, declared map[string][]string) *refusal {
	got := make([]string, len(members))
	byValue := map[int]string{}
	for i, m := range members {
		got[i] = m.name
		if other, dup := byValue[m.value]; dup {
			return &refusal{id: id, reason: fmt.Sprintf("members %s and %s share the value %d: a source specification could not tell them apart", other, m.name, m.value)}
		}
		byValue[m.value] = m.name
	}
	slices.Sort(got)
	if want := slices.Sorted(maps.Keys(declared)); !slices.Equal(got, want) {
		return &refusal{id: id, reason: fmt.Sprintf("members changed: upstream %v, manifest %v: a new upstream source needs a family decision", got, want)}
	}
	return nil
}
