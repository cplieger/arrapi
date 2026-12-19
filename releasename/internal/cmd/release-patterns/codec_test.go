package main

import (
	"encoding/json"
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"
)

const (
	codecPath    = "docs/json/sonarr/cf/wide.json"
	codecTrashID = "1b2c3d4e5f60718293a4b5c6d7e8f9a0"
	// fixtureCodecCF is a codec family file: its family spec and a negated
	// Source condition on a member no Source stands for, its policy.
	fixtureCodecCF = `{
  "trash_id": "1b2c3d4e5f60718293a4b5c6d7e8f9a0",
  "name": "Wide",
  "specifications": [
    {"name": "wide", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true,
     "fields": {"value": "\\bwide265\\b"}},
    {"name": "Not Raw", "implementation": "SourceSpecification", "negate": true, "required": true,
     "fields": {"value": 2}}
  ]
}
`
	rawEnum = "Unknown,\n        Online,\n        Raw\n"
)

// codecFixture is the base fixture with a Raw enum member no Source stands
// for and one codec row that names it in its policy.
func codecFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.files[fixtureRepo+"/"+enumPath] = strings.Replace(fixtureEnum, "Unknown,\n        Online\n", rawEnum, 1)
	f.files[trashRepo+"/"+codecPath] = fixtureCodecCF
	enum := f.manifest["symbols"].([]any)[2].(map[string]any)
	enum["members"] = map[string][]string{"Unknown": {"SourceUnknown"}, "Online": {"Stream"}, "Raw": {}}
	f.manifest["custom_formats"] = append(f.manifest["custom_formats"].([]any), map[string]any{
		"id": "codec/wide", "codec": "CodecWide", "files": map[string]any{
			"sonarr": map[string]any{
				"path": codecPath, "trash_id": codecTrashID, "specs": []string{"Not Raw", "wide"}, "family": "wide",
				"policy": []any{map[string]any{"spec": "Not Raw", "implementation": "SourceSpecification", "negate": true}},
			},
		},
	})
	return f
}

func codecRow(f *fixture) map[string]any {
	formats := f.manifest["custom_formats"].([]any)
	return formats[len(formats)-1].(map[string]any)
}

func codecFile(f *fixture) map[string]any {
	return codecRow(f)["files"].(map[string]any)["sonarr"].(map[string]any)
}

// emittedFamily holds the generated table to exactly one codec/wide row with
// releasename.CodecWide, no label and one spec: the title pattern \bwide265\b.
func emittedFamily(t *testing.T, f *fixture) {
	t.Helper()
	var rows []tableRow
	for _, r := range readTable(t, rootPath(f.root, generated), "formatTable") {
		if r.id == "codec/wide" {
			rows = append(rows, r)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("%d codec/wide rows, want 1", len(rows))
	}
	if r := rows[0].fields; r["Codec"] != "releasename.CodecWide" || r["Label"] != "" {
		t.Errorf("codec/wide row: Codec %q, Label %q; want releasename.CodecWide and none", r["Codec"], r["Label"])
	}
	specs := readList(t, rows[0].fields["Specs"])
	if len(specs) != 1 {
		t.Fatalf("codec/wide row: %d specs, want the family's alone", len(specs))
	}
	kind, _ := strconv.Unquote(specs[0].fields["Kind"])
	pattern, _ := strconv.Unquote(specs[0].fields["Pattern"])
	if kind != "title" || pattern != `\bwide265\b` {
		t.Errorf("codec/wide spec: Kind %q, Pattern %q; want title %s", kind, pattern, `\bwide265\b`)
	}
}

// TestGenerateCodecFamily: the policy spec is checked, not read, so a Source
// member no Source stands for imports there.
func TestGenerateCodecFamily(t *testing.T) {
	f := codecFixture(t)
	f.write(t)
	if code, stderr := f.generate(t); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	emittedFamily(t, f)
}

// TestGenerateCodecFamilyAfterItsPolicy: with the policy spec first, the one
// spec emitted is the family, and testdata/upstream.json records it at the
// position the reader's oracle looks it up.
func TestGenerateCodecFamilyAfterItsPolicy(t *testing.T) {
	f := codecFixture(t)
	first, second := strings.Index(fixtureCodecCF, `    {"name": "wide"`), strings.Index(fixtureCodecCF, `    {"name": "Not Raw"`)
	end := strings.LastIndex(fixtureCodecCF, "\n  ]")
	f.files[trashRepo+"/"+codecPath] = fixtureCodecCF[:first] + fixtureCodecCF[second:end] + ",\n" + strings.TrimSuffix(fixtureCodecCF[first:second], ",\n") + fixtureCodecCF[end:]
	f.write(t)
	if code, stderr := f.generate(t); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	b, err := os.ReadFile(rootPath(f.root, upstreamFile))
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]struct{ Pattern, Spec string }
	if err := json.Unmarshal(b, &recorded); err != nil {
		t.Fatal(err)
	}
	if r := recorded["codec/wide episode 0"]; r.Spec != "wide" || r.Pattern != `\bwide265\b` {
		t.Errorf("upstream.json codec/wide episode 0 = %+v, want the family spec", r)
	}
	if _, ok := recorded["codec/wide episode 1"]; ok {
		t.Error("upstream.json records a second spec of the codec row")
	}
	emittedFamily(t, f)
}

// TestGenerateRefusesCodecRows: each wrong codec row or Source condition is
// refused, and nothing is written.
func TestGenerateRefusesCodecRows(t *testing.T) {
	spec := func(f *fixture, old, new string) {
		f.files[trashRepo+"/"+codecPath] = strings.Replace(fixtureCodecCF, old, new, 1)
	}
	for _, c := range []struct {
		name   string
		change func(*fixture)
		want   string
	}{
		{"a label and a codec", func(f *fixture) { codecRow(f)["label"] = "WIDE" }, "codec/wide: a label or a codec, exactly one"},
		{"neither", func(f *fixture) { delete(codecRow(f), "codec") }, "codec/wide: a label or a codec, exactly one"},
		{"a family that is no spec", func(f *fixture) { codecFile(f)["family"] = "other" }, "the family and policy specs must be the specs, once each"},
		{"a spec with no role", func(f *fixture) { delete(codecFile(f), "policy") }, "the family and policy specs must be the specs, once each"},
		{"an empty policy name", func(f *fixture) {
			codecFile(f)["policy"] = append(codecFile(f)["policy"].([]any), map[string]any{"spec": "", "implementation": "ReleaseTitleSpecification", "negate": false})
			codecFile(f)["specs"] = []string{"", "Not Raw", "wide"}
		}, "the family and policy specs must be the specs, once each"},
		{"the family also a policy spec", func(f *fixture) {
			codecFile(f)["policy"] = append(codecFile(f)["policy"].([]any), map[string]any{"spec": "wide", "implementation": "ReleaseTitleSpecification", "negate": false})
			codecFile(f)["specs"] = []string{"Not Raw", "wide", "wide"}
		}, "the family and policy specs must be the specs, once each"},
		{"a family on a streaming row", func(f *fixture) {
			f.manifest["custom_formats"].([]any)[0].(map[string]any)["files"].(map[string]any)["sonarr"].(map[string]any)["family"] = "Streamer"
		}, "a family or policy on a streaming format"},
		{"a negated family", func(f *fixture) {
			spec(f, `"negate": false, "required": true,
     "fields": {"value": "\\bwide265\\b"}`, `"negate": true, "required": true,
     "fields": {"value": "\\bwide265\\b"}`)
		}, "spec wide: a codec family is a required, positive ReleaseTitle pattern"},
		{"a family not required", func(f *fixture) {
			spec(f, `"negate": false, "required": true,
     "fields": {"value": "\\bwide265\\b"}`, `"negate": false, "required": false,
     "fields": {"value": "\\bwide265\\b"}`)
		}, "spec wide: a codec family is a required, positive ReleaseTitle pattern"},
		{"an empty family", func(f *fixture) { spec(f, `"\\bwide265\\b"`, `""`) }, "spec wide: a codec family is a required, positive ReleaseTitle pattern"},
		{"a family that is no title pattern", func(f *fixture) {
			spec(f, `{"name": "wide", "implementation": "ReleaseTitleSpecification"`, `{"name": "wide", "implementation": "ReleaseGroupSpecification"`)
		}, "spec wide: a codec family is a required, positive ReleaseTitle pattern"},
		{"a policy spec of another implementation", func(f *fixture) {
			spec(f, `"implementation": "SourceSpecification", "negate": true`, `"implementation": "ResolutionSpecification", "negate": true`)
		}, "spec Not Raw: ResolutionSpecification, negate true, is not the policy the manifest records"},
		{"a policy spec no longer negated", func(f *fixture) {
			spec(f, `"implementation": "SourceSpecification", "negate": true`, `"implementation": "SourceSpecification", "negate": false`)
		}, "spec Not Raw: SourceSpecification, negate false, is not the policy the manifest records"},
		{"a codec that is no constant", func(f *fixture) { codecRow(f)["codec"] = "CodecNarrow" }, `"CodecNarrow" is not a releasename.Codec`},
		{"a streaming Source condition on a member no Source stands for", func(f *fixture) {
			f.files[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `"fields": {"value": 1}`, `"fields": {"value": 2}`, 1)
		}, "spec Online: a Source condition on Raw is not read: remux is read apart from the source"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := codecFixture(t)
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
