// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors

package upstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/table"
	"github.com/dlclark/regexp2/v2"
)

var sourceNames = []string{
	"SourceUnknown", "BluRay", "Remux", "BDRip", "BRRip", "WebDL", "WebRip", "HDTV", "SDTV", "PDTV", "DSR",
	"TVRip", "RawHD", "DVDSource", "DVDR", "Cam", "Telesync", "Telecine", "Screener", "Regional", "Workprint",
}

var cutNames = []string{
	"Theatrical", "Extended", "Directors", "Ultimate", "Final", "Assembly", "Recut", "Despecialized",
	"Special", "Unrated", "Uncut", "Uncensored", "FanEdit",
}

func cutLabel(c releasename.Cut) string {
	var out []string
	for i, n := range cutNames {
		if c&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

// label is a Parsed as testdata/golden/labels.json spells it.
func label(p releasename.Parsed) [4]string {
	return [4]string{sourceNames[p.Source], p.Group, p.Service, cutLabel(p.Cut)}
}

// pinned are labels asserted by hand, independent of labels.json, so an
// UPDATE_GOLDEN run cannot bless a regression on them.
var pinned = []struct {
	name string
	kind releasename.Kind
	want [4]string
}{
	{"Movie_2020_BluRay_x264-GRP", releasename.Movie, [4]string{"BluRay", "GRP", "", ""}},
	{"Show.S01.720p.HDTV.x264-E02", releasename.Episode, [4]string{"HDTV", "", "", ""}},
	{"Show.S01E01.720p.HDTV.x264-1A2B3C4D", releasename.Episode, [4]string{"HDTV", "", "", ""}},
	{"Show.S01E01.HDTV.x264-1080p", releasename.Episode, [4]string{"HDTV", "", "", ""}},
	{"Show.S01E01.HS.1080p.BluRay.x264-GRP", releasename.Episode, [4]string{"BluRay", "GRP", "", ""}},
	{"Show.S01E01.DCU.1080p.BluRay.x264-GRP", releasename.Episode, [4]string{"BluRay", "GRP", "", ""}},
	{"Show.S01E01.MY5.1080p.BluRay.x264-GRP", releasename.Episode, [4]string{"BluRay", "GRP", "", ""}},
	{"Show.S01E01.DCU.1080p.WEB-DL.x264-GRP", releasename.Episode, [4]string{"WebDL", "GRP", "DCU", ""}},
	{"Movie.2020.Extended.Cut.1080p.BluRay.x264-GRP", releasename.Movie, [4]string{"BluRay", "GRP", "", "Extended"}},
}

// goldenLabels is testdata/golden/labels.json: per kind, each corpus name's
// label.
type goldenLabels map[string]map[string][4]string

const updateGolden = "UPDATE_GOLDEN=1 go test ./releasename/upstream/ -run '^TestGoldenLabels$'"

func TestGoldenLabels(t *testing.T) {
	for _, c := range pinned {
		t.Run("pinned "+c.name, func(t *testing.T) {
			if got := label(Parse(c.name, c.kind)); got != c.want {
				t.Errorf("Parse = %q, want %q", got, c.want)
			}
		})
	}
	got := goldenLabels{"episode": {}, "movie": {}}
	for _, name := range corpusNames(t) {
		got["episode"][name] = label(Parse(name, releasename.Episode))
		got["movie"][name] = label(Parse(name, releasename.Movie))
	}
	encoded := encodeLabels(t, got)
	const file = "testdata/golden/labels.json"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(file, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	stored, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v; record it with %s", err, updateGolden)
	}
	if bytes.Equal(stored, encoded) {
		return
	}
	var want goldenLabels
	if err := json.Unmarshal(stored, &want); err != nil {
		t.Fatalf("%s: %v; re-record it with %s", file, err, updateGolden)
	}
	for _, kind := range []string{"episode", "movie"} {
		for _, name := range slices.Sorted(maps.Keys(got[kind])) {
			if w, ok := want[kind][name]; !ok || w != got[kind][name] {
				t.Errorf("%s %q: Parse = %q, golden %q", kind, name, got[kind][name], w)
			}
		}
		for name := range want[kind] {
			if _, ok := got[kind][name]; !ok {
				t.Errorf("%s %q: in the golden file, not in the corpus", kind, name)
			}
		}
	}
	t.Errorf("labels differ from %s; review the diff, then re-record with %s", file, updateGolden)
}

// encodeLabels writes one name per line, sorted, so a re-recording's diff
// reads as the labels that moved.
func encodeLabels(t *testing.T, g goldenLabels) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("{")
	for i, kind := range []string{"episode", "movie"} {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "\n  %q: {", kind)
		for j, name := range slices.Sorted(maps.Keys(g[kind])) {
			if j > 0 {
				b.WriteString(",")
			}
			b.WriteString("\n    ")
			b.Write(compact(t, name))
			b.WriteString(": ")
			b.Write(compact(t, g[kind][name]))
		}
		b.WriteString("\n  }")
	}
	b.WriteString("\n}\n")
	return b.Bytes()
}

func compact(t *testing.T, v any) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// corpusNames is the golden names and every upstream fixture case's name.
func corpusNames(t *testing.T) []string {
	files := readFixtures(t)
	if err := checkFormatted(files); err != nil {
		t.Fatal(err)
	}
	var golden struct{ Names []string }
	readJSON(t, "testdata/golden/names.json", &golden)
	names := map[string]bool{}
	for _, n := range golden.Names {
		names[n] = true
	}
	for _, f := range files {
		for _, m := range f.Methods {
			if slices.Contains(formatted, m.Name) {
				continue
			}
			for _, c := range m.Cases {
				if n, ok := c.str(0); ok {
					names[n] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

type fixtureFile struct {
	Upstream string
	Methods  []fixtureMethod
}

type fixtureMethod struct {
	Name  string
	Body  []string
	Cases []fixtureCase
}

// fixtureCase is one [TestCase] row: each argument a JSON string, null or
// {"code": text}.
type fixtureCase []json.RawMessage

func (c fixtureCase) str(i int) (string, bool) {
	var s string
	if i >= len(c) || string(c[i]) == "null" || json.Unmarshal(c[i], &s) != nil {
		return "", false
	}
	return s, true
}

// label is the label a group or edition case asserts, its second argument:
// a string, or none when it is null or absent; ok is false for any other
// value, which the case cannot mean as a label.
func (c fixtureCase) label() (string, bool) {
	if len(c) < 2 || string(c[1]) == "null" {
		return "", true
	}
	return c.str(1)
}

func readFixtures(t *testing.T) map[string]fixtureFile {
	t.Helper()
	var files map[string]fixtureFile
	readJSON(t, "testdata/golden/fixtures.json", &files)
	return files
}

// Each arr Quality's source as the Source labels it stands for: Sonarr's by
// Quality member (Qualities/Quality.cs), Radarr's by QualitySource and
// Modifier. Bluray at 720p and below also takes Remux, which the arrs file
// as Bluray at those sizes; RAWHD also takes HDTV, since MPEG2Regex, which
// turns an HDTV capture into RAWHD, is not imported.
var (
	tvSources   = []releasename.Source{releasename.HDTV, releasename.SDTV, releasename.PDTV, releasename.DSR, releasename.TVRip}
	discSources = []releasename.Source{releasename.BluRay, releasename.BDRip, releasename.BRRip}
	smallDisc   = []releasename.Source{releasename.BluRay, releasename.BDRip, releasename.BRRip, releasename.Remux}

	sonarrQualities = map[string][]releasename.Source{
		"Unknown": {releasename.SourceUnknown},
		"SDTV":    tvSources, "HDTV720p": tvSources, "HDTV1080p": tvSources, "HDTV2160p": tvSources,
		"RAWHD":     {releasename.RawHD, releasename.HDTV},
		"WEBDL480p": {releasename.WebDL}, "WEBDL720p": {releasename.WebDL}, "WEBDL1080p": {releasename.WebDL}, "WEBDL2160p": {releasename.WebDL},
		"WEBRip480p": {releasename.WebRip}, "WEBRip720p": {releasename.WebRip}, "WEBRip1080p": {releasename.WebRip}, "WEBRip2160p": {releasename.WebRip},
		"Bluray480p": smallDisc, "Bluray576p": smallDisc, "Bluray720p": smallDisc,
		"Bluray1080p": discSources, "Bluray2160p": discSources,
		"Bluray1080pRemux": {releasename.Remux}, "Bluray2160pRemux": {releasename.Remux},
		"DVD": {releasename.DVDSource},
	}
	radarrQualities = map[string][]releasename.Source{
		"UNKNOWN": {releasename.SourceUnknown}, "CAM": {releasename.Cam}, "TELESYNC": {releasename.Telesync}, "TELECINE": {releasename.Telecine}, "WORKPRINT": {releasename.Workprint},
		"TV": tvSources, "TV RAWHD": {releasename.RawHD, releasename.HDTV},
		"DVD": {releasename.DVDSource}, "DVD REMUX": {releasename.DVDR}, "DVD SCREENER": {releasename.Screener}, "DVD REGIONAL": {releasename.Regional},
		"WEBDL": {releasename.WebDL}, "WEBRIP": {releasename.WebRip},
		"BLURAY": discSources, "BLURAY small": smallDisc, "BLURAY REMUX": {releasename.Remux}, "BLURAY BRDISK": {releasename.BluRay},
	}
)

// qualityAssertion reads the Quality, or Radarr's QualitySource, Resolution
// and Modifier, that a ParseAndVerifyQuality call names.
func qualityAssertion(args []string) ([]releasename.Source, string, bool) {
	var source, modifier, resolution string
	for _, tok := range args {
		if q, ok := strings.CutPrefix(tok, "Quality."); ok {
			srcs, known := sonarrQualities[q]
			return srcs, "Quality." + q, known
		}
		if v, ok := strings.CutPrefix(tok, "QualitySource."); ok {
			source = v
		}
		if v, ok := strings.CutPrefix(tok, "Modifier."); ok {
			modifier = v
		}
		if v, ok := strings.CutPrefix(tok, "Resolution."); ok {
			resolution = v
		}
	}
	key := strings.TrimSpace(source + " " + modifier)
	if key == "BLURAY" && slices.Contains([]string{"R480p", "R576p", "R720p"}, resolution) {
		key = "BLURAY small"
	}
	srcs, known := radarrQualities[key]
	return srcs, "QualitySource." + key, known && source != ""
}

// unasserted are the upstream methods whose assertions no label carries:
// revision and version numbers.
var unasserted = []string{"should_be_able_to_parse_repack", "should_be_able_to_parse_anime_version"}

// formatted are the upstream methods whose body builds each release name
// from its case's arguments with string.Format, so no argument is a name the
// corpus or the assertions read; checkFormatted holds every entry to that.
var formatted = []string{"parsing_our_own_quality_enum_name", "should_parse_quality_from_other_source"}

// checkFormatted refuses a formatted entry that names no fixture method, or
// a method of that name whose body does not pass a name it builds with
// string.Format to the parser.
func checkFormatted(files map[string]fixtureFile) error {
	for _, name := range formatted {
		found := false
		for _, id := range slices.Sorted(maps.Keys(files)) {
			for _, m := range files[id].Methods {
				if m.Name != name {
					continue
				}
				if found = true; !formatsItsNames(m.Body) {
					return fmt.Errorf("%s %s is listed as formatted, but its body does not parse a name it builds with string.Format", id, name)
				}
			}
		}
		if !found {
			return fmt.Errorf("%s is listed as formatted, but no fixture holds it", name)
		}
	}
	return nil
}

// fixtureExceptions is testdata/fixture_exceptions.json: per fixture id,
// the case names Parse answers differently on purpose, each with the label
// it gives instead and why.
type fixtureExceptions map[string]map[string]struct{ Want, Reason string }

// assertion is what one fixture case asserts: a Source set, a group or an
// edition.
type assertion struct {
	sources        []releasename.Source
	group, edition string
	kind           string
}

// assertions reads each case of a fixture method from what its body calls;
// a method it cannot read fails the test, so a new upstream method is
// classified before it counts.
func assertions(t *testing.T, id, name string, body []string, c fixtureCase) (assertion, bool) {
	expected := func() string {
		s, ok := c.label()
		if !ok {
			t.Errorf("%s %s: a case whose label is not a string: %s", id, name, c[1])
		}
		return s
	}
	switch {
	case slices.Contains(formatted, name):
		return assertion{}, false
	case slices.Contains(body, "ParseAndVerifyQuality"):
		srcs, what, known := qualityAssertion(body[slices.Index(body, "ParseAndVerifyQuality")+1:])
		if !known {
			t.Errorf("%s %s: %s has no row in sonarrQualities or radarrQualities", id, name, what)
		}
		return assertion{kind: "source", sources: srcs}, known
	case slices.Contains(body, "result.SourceDetectionSource.Should"):
		i := slices.Index(body, "result.SourceDetectionSource.Should")
		for _, tok := range body[i+1:] {
			switch tok {
			case "QualityDetectionSource.Name":
				return assertion{kind: "named source"}, true
			case "QualityDetectionSource.Unknown", "QualityDetectionSource.Extension":
				return assertion{kind: "source", sources: []releasename.Source{releasename.SourceUnknown}}, true
			}
		}
	case slices.Contains(body, "Parser.ReleaseGroupParser.ParseReleaseGroup"):
		return assertion{kind: "group", group: expected()}, true
	case slices.Contains(body, "parsed.Edition.Should"):
		return assertion{kind: "edition", edition: expected()}, true
	case slices.Contains(unasserted, name):
		return assertion{}, false
	}
	t.Errorf("%s %s: asserts nothing TestFixtureAssertions reads; classify it", id, name)
	return assertion{}, false
}

// formatsItsNames reports whether body assigns string.Format's result to a
// variable (var X = string.Format) and passes X to the parser with no other
// mention of X between, so no reassignment can replace the formatted name.
func formatsItsNames(body []string) bool {
	for i := 0; i+2 < len(body); i++ {
		if body[i] != "var" || body[i+2] != "string.Format" {
			continue
		}
		for j := i + 3; j+1 < len(body) && body[j] != body[i+1]; j++ {
			if (body[j] == "ParseAndVerifyQuality" || body[j] == "QualityParser.ParseQuality") && body[j+1] == body[i+1] {
				return true
			}
		}
	}
	return false
}

func TestCheckFormatted(t *testing.T) {
	format := fixtureMethod{Name: formatted[1], Body: []string{"var", "title", "string.Format", "qualityString.Replace", "ParseAndVerifyQuality", "title", "quality"}}
	for _, c := range []struct {
		files map[string]fixtureFile
		name  string
		want  string
	}{
		{name: "every listed method formats its names", files: map[string]fixtureFile{
			"quality/episode": {Methods: []fixtureMethod{{Name: formatted[0], Body: []string{"var", "fileName", "string.Format", "quality.Name", "var", "result", "QualityParser.ParseQuality", "fileName"}}}},
			"quality/movie":   {Methods: []fixtureMethod{format}},
		}},
		{name: "a listed method that is gone", files: map[string]fixtureFile{
			"quality/movie": {Methods: []fixtureMethod{format}},
		}, want: formatted[0] + " is listed as formatted, but no fixture holds it"},
		{name: "a listed method without string.Format", files: map[string]fixtureFile{
			"quality/episode": {Methods: []fixtureMethod{{Name: formatted[0], Body: []string{"ParseAndVerifyQuality", "title"}}}},
			"quality/movie":   {Methods: []fixtureMethod{format}},
		}, want: "quality/episode " + formatted[0] + " is listed as formatted, but its body does not parse a name it builds with string.Format"},
		{name: "a formatted name reassigned before the parse", files: map[string]fixtureFile{
			"quality/episode": {Methods: []fixtureMethod{{Name: formatted[0], Body: []string{"var", "title", "string.Format", "title", "qualityString", "ParseAndVerifyQuality", "title", "quality"}}}},
			"quality/movie":   {Methods: []fixtureMethod{format}},
		}, want: "quality/episode " + formatted[0] + " is listed as formatted, but its body does not parse a name it builds with string.Format"},
		{name: "string.Format kept only for a message", files: map[string]fixtureFile{
			"quality/episode": {Methods: []fixtureMethod{{Name: formatted[0], Body: []string{"var", "message", "string.Format", "ParseAndVerifyQuality", "title", "message"}}}},
			"quality/movie":   {Methods: []fixtureMethod{format}},
		}, want: "quality/episode " + formatted[0] + " is listed as formatted, but its body does not parse a name it builds with string.Format"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := checkFormatted(c.files)
			if c.want == "" && err != nil || c.want != "" && fmt.Sprint(err) != c.want {
				t.Errorf("checkFormatted = %v, want %q", err, c.want)
			}
		})
	}
}

// TestFixtureCaseArguments: a case's name is a JSON string and nothing else;
// its label is a string, or none when null or absent.
func TestFixtureCaseArguments(t *testing.T) {
	for _, c := range []struct {
		name, row string
		first     string
		firstOK   bool
		label     string
		labelOK   bool
	}{
		{"a name and a label", `["a","g"]`, "a", true, "g", true},
		{"a null label", `["a",null]`, "a", true, "", true},
		{"no label", `["a"]`, "a", true, "", true},
		{"a code label", `["a",{"code":"'x'"}]`, "a", true, "", false},
		{"a number label", `["a",7]`, "a", true, "", false},
		{"a null name", `[null,"g"]`, "", false, "g", true},
		{"an empty name", `["","g"]`, "", true, "g", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var fc fixtureCase
			if err := json.Unmarshal([]byte(c.row), &fc); err != nil {
				t.Fatal(err)
			}
			if first, ok := fc.str(0); first != c.first || ok != c.firstOK {
				t.Errorf("str(0) = %q, %v; want %q, %v", first, ok, c.first, c.firstOK)
			}
			if label, ok := fc.label(); label != c.label || ok != c.labelOK {
				t.Errorf("label = %q, %v; want %q, %v", label, ok, c.label, c.labelOK)
			}
		})
	}
}

// TestFixtureAssertions checks Parse against the labels the arrs' own tests
// assert, so re-recording labels.json cannot hide a regression.
func TestFixtureAssertions(t *testing.T) {
	var except fixtureExceptions
	readJSON(t, "testdata/fixture_exceptions.json", &except)
	used := map[string]bool{}
	files := readFixtures(t)
	if err := checkFormatted(files); err != nil {
		t.Error(err)
	}
	for _, id := range slices.Sorted(maps.Keys(files)) {
		f := files[id]
		kind := releasename.Episode
		if f.Upstream == "radarr" {
			kind = releasename.Movie
		}
		t.Run(strings.ReplaceAll(id, "/", " "), func(t *testing.T) {
			for _, m := range f.Methods {
				for _, c := range m.Cases {
					name, ok := c.str(0)
					a, read := assertions(t, id, m.Name, m.Body, c)
					if !read {
						continue
					}
					if !ok {
						t.Errorf("%s: a case whose first argument is not a name", m.Name)
						continue
					}
					got, want := fixtureAnswer(name, kind, a), fixtureWant(a)
					if e, listed := except[id][name]; listed {
						used[id+" "+name] = true
						if got != e.Want {
							t.Errorf("%s %q: Parse gives %s, the exception says %s (%s)", m.Name, name, got, e.Want, e.Reason)
						}
						continue
					}
					if !slices.Contains(want, got) {
						t.Errorf("%s %q: Parse gives %s, upstream asserts %v", m.Name, name, got, want)
					}
				}
			}
		})
	}
	for id, names := range except {
		for name := range names {
			if !used[id+" "+name] {
				t.Errorf("exception %s %q matches no fixture case", id, name)
			}
		}
	}
}

func fixtureAnswer(name string, k releasename.Kind, a assertion) string {
	p := Parse(name, k)
	switch a.kind {
	case "group":
		return "group " + p.Group
	case "edition":
		return "edition " + firstEdition(spacedName(name))
	case "named source":
		if p.Source == releasename.SourceUnknown {
			return "source SourceUnknown"
		}
		return "named source"
	}
	return "source " + sourceNames[p.Source]
}

func fixtureWant(a assertion) []string {
	switch a.kind {
	case "group":
		return []string{"group " + a.group}
	case "edition":
		return []string{"edition " + a.edition}
	case "named source":
		return []string{"named source"}
	}
	var out []string
	for _, s := range a.sources {
		out = append(out, "source "+sourceNames[s])
	}
	return out
}

// spacedName is the text Parse reads cuts from.
func spacedName(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(clamp(name), "_", " "))
}

func TestCutTokensEqual(t *testing.T) {
	cases := []struct {
		a, b string
		want releasename.Cut
	}{
		{"Movie.2012.Extended.Cut.1080p", "Movie 2012 Extended Cut 1080p", releasename.CutExtended},
		{"Movie.2012.Directors.Cut", "Movie 2012 Director's Cut", releasename.CutDirectors},
		{"Movie_2012_Directors_Cut", "Movie 2012 Director s Cut", releasename.CutDirectors},
		{"Movie.2012.Fan.Edit", "Movie 2012 FanEdit", releasename.CutFanEdit},
		{"Movie.2012.Extended.Directors.Cut.Fan.Edit", "Movie (Extended Directors Cut Fan Edit) 2012", releasename.CutExtended | releasename.CutDirectors | releasename.CutFanEdit},
		{"Movie.2012.Recut.Final.Cut", "Movie 2012 Recut Final Cut", releasename.CutRecut | releasename.CutFinal},
		{"Movie.2012.Extended.Theatrical.Version.IMAX", "Movie 2012 Extended Theatrical Version", releasename.CutExtended | releasename.CutTheatrical},
		{"Movie.2012.Special.Edition.Remastered", "Movie 2012 Special Edition", releasename.CutSpecial},
		{"Movie.2012.Uncut", "Movie 2012 UNCUT", releasename.CutUncut},
		{"Movie.2012.IMAX", "Movie 2012 Remastered", 0},
		{"Movie.2012.IMAX.Directors.Cut", "Movie 2012 IMAX Director's Cut", releasename.CutDirectors},
		{"Movie.2012.Remastered.Extended.Cut", "Movie 2012 Remastered Extended Cut", releasename.CutExtended},
		{"Apocalypse.Now.1979.Redux.Extended.Cut.1080p", "Apocalypse Now 1979 Redux Extended Cut", releasename.CutExtended},
		{"Movie.2012.Open.Matte.Uncut.Fan.Edit", "Movie 2012 Open Matte Uncut Fan Edit", releasename.CutUncut | releasename.CutFanEdit},
		{"Jaws.1975.Remastered.1080p.BluRay.x264-UNCUT", "Jaws 1975 Remastered 1080p BluRay x264-UNCUT", 0},
		{"Movie.2012.Uncut.1080p.BluRay.x264-UNCUT", "Movie 2012 Uncut 1080p BluRay x264-UNCUT", releasename.CutUncut},
	}
	for _, c := range cases {
		t.Run(c.a, func(t *testing.T) {
			a, b := Parse(c.a, releasename.Movie).Cut, Parse(c.b, releasename.Episode).Cut
			if a != c.want || b != c.want {
				t.Errorf("cuts %q and %q, want %q for both", cutLabel(a), cutLabel(b), cutLabel(c.want))
			}
		})
	}
}

func firstEdition(s string) string {
	if e := tables().editions(s, len(s)); len(e) > 0 {
		return e[0]
	}
	return ""
}

// TestEditionsMatchDotNetMatches checks the editions step against regexp2:
// the first against Radarr's ReportEditionRegex (^.+? before EditionRegex),
// all of them against EditionRegex's matches from the second rune.
func TestEditionsMatchDotNetMatches(t *testing.T) {
	var upstream map[string]upstreamPattern
	readJSON(t, "testdata/upstream.json", &upstream)
	report := regexp2.MustCompile(`^.+?`+upstream["edition/movie"].Pattern, regexp2.IgnoreCase)
	edition := regexp2.MustCompile(upstream["edition/movie"].Pattern, regexp2.IgnoreCase)
	for _, name := range append(corpusNames(t), append(oracleNames, "Movie.2012\nIMAX.Directors.Cut")...) {
		s := spacedName(name)
		got := tables().editions(s, len(s))
		if !strings.Contains(s, "\n") {
			first := ""
			m, err := report.FindStringMatch(s)
			if err != nil {
				t.Fatal(err)
			}
			if m != nil {
				first = strings.ReplaceAll(m.GroupByName("edition").String(), ".", " ")
			}
			if len(got) > 0 && got[0] != first || len(got) == 0 && first != "" {
				t.Errorf("%q: first edition %q, ReportEditionRegex %q", s, got, first)
			}
		}
		var want []string
		if s != "" {
			_, w := utf8.DecodeRuneInString(s)
			m, err := edition.FindStringMatchStartingAt(s, w)
			for ; m != nil && err == nil; m, err = edition.FindNextMatch(m) {
				want = append(want, strings.ReplaceAll(m.GroupByName("edition").String(), ".", " "))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: editions %q, EditionRegex's matches %q", s, got, want)
		}
	}
}

func TestParseReadsMaxNameLen(t *testing.T) {
	prefix := strings.Repeat("a", releasename.MaxNameLen-len("é")+1) // é straddles the cut
	name := prefix + "é.BluRay.x264-GRP"
	if got := Parse(name, releasename.Movie); got != (releasename.Parsed{}) {
		t.Errorf("Parse read past MaxNameLen: %+v", got)
	}
	if got := clamp(name); !utf8.ValidString(got) || len(got) > releasename.MaxNameLen {
		t.Errorf("clamp gave %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

func TestParseNeedsAKind(t *testing.T) {
	for _, k := range []releasename.Kind{0, 3, 255} {
		if got := Parse("Show.S01E01.1080p.AMZN.WEB-DL-GRP", k); got != (releasename.Parsed{}) {
			t.Errorf("Parse with Kind %d = %+v, want the zero Parsed", k, got)
		}
	}
}

// TestSourceOfSeveralLabels holds Parse to the order its godoc states:
// upstream's ParseQualityName checks raw HD before its source table, reads
// that table's last match, and falls back to a remux token and the other
// source table's first match.
func TestSourceOfSeveralLabels(t *testing.T) {
	for _, k := range []releasename.Kind{releasename.Episode, releasename.Movie} {
		for name, want := range map[string]releasename.Source{
			"Title.Raw-HD.WEB-DL-GRP": releasename.RawHD,
			"Title.HDTV.WEB-DL-GRP":   releasename.WebDL,
			"Title.WEB-DL.HDTV-GRP":   releasename.HDTV,
			"Title.HD-TV.SD-TV-GRP":   releasename.HDTV,
			"Title.Remux-GRP":         releasename.Remux,
		} {
			if got := Parse(name, k).Source; got != want {
				t.Errorf("Parse(%q, %d).Source = %v, want %v", name, k, got, want)
			}
		}
	}
}

func TestServiceOfTwoFormatsIsNone(t *testing.T) {
	one := Parse("Show.S01E01.1080p.AMZN.WEB-DL-GRP", releasename.Episode)
	if one.Service != "AMZN" {
		t.Fatalf("one service: %q, want AMZN", one.Service)
	}
	if got := Parse("Show.S01E01.1080p.AMZN.NF.WEB-DL-GRP", releasename.Episode).Service; got != "" {
		t.Errorf("two services: %q, want none", got)
	}
}

// FuzzParse_bounded: labels in their sets, a group a substring of the name,
// and nothing past MaxNameLen read.
func FuzzParse_bounded(f *testing.F) {
	for _, c := range pinned {
		f.Add(c.name, uint8(c.kind))
	}
	f.Add("[SubGroup] Show - 01 [1080p].mkv", uint8(releasename.Episode))
	f.Add("Movie.2020.Extended.Cut.2160p.UHD.BluRay.Remux-GRP", uint8(releasename.Movie))
	f.Fuzz(func(t *testing.T, name string, kind uint8) {
		k := releasename.Kind(kind)
		p := Parse(name, k)
		if k != releasename.Episode && k != releasename.Movie && p != (releasename.Parsed{}) {
			t.Errorf("Kind %d read %+v", k, p)
		}
		if int(p.Source) >= len(sourceNames) {
			t.Errorf("source %d outside the set", p.Source)
		}
		if p.Cut>>len(cutNames) != 0 {
			t.Errorf("cut %b sets a bit outside the set", p.Cut)
		}
		if !strings.Contains(name, p.Group) {
			t.Errorf("group %q is not in the name", p.Group)
		}
		if s := p.Service; s != "" && !slices.ContainsFunc(formatTable, func(f table.Format) bool { return f.Label == s }) {
			t.Errorf("service %q is no format's label", s)
		}
		if long := name + strings.Repeat(".", releasename.MaxNameLen); Parse(long+".2160p.BluRay.Extended.Cut-GRP", k) != Parse(long, k) {
			t.Errorf("Parse reads past MaxNameLen")
		}
	})
}
