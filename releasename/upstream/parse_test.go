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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/table"
	"github.com/dlclark/regexp2/v2"
)

var sourceNames = []string{
	"SourceUnknown", "BluRay", "BDRip", "BRRip", "WebDL", "WebRip", "HDTV", "SDTV", "PDTV", "DSR",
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

// label is a Parsed as testdata/golden/labels.json spells it: source, group,
// service, cut, resolution, revision, codec and remux.
func label(p releasename.Parsed) [8]string {
	l := [8]string{sourceNames[p.Source], p.Group, p.Service, cutLabel(p.Cut), "", revisionLabel(p.Revision), codecLabel(p.Codec), ""}
	if p.Resolution != 0 {
		l[4] = strconv.Itoa(int(p.Resolution))
	}
	if p.Remux {
		l[7] = "remux"
	}
	return l
}

func revisionLabel(r releasename.Revision) string {
	var out []string
	if r.HasVersion {
		out = append(out, "v"+strconv.Itoa(int(r.Version)))
	}
	if r.Proper {
		out = append(out, "proper")
	}
	if r.Repack {
		out = append(out, "repack")
	}
	if r.Real > 0 {
		out = append(out, "real"+strconv.Itoa(int(r.Real)))
	}
	return strings.Join(out, " ")
}

var codecNames = []string{"H264", "H265", "H266", "AV1", "VC1", "MPEG2", "XviD", "DivX"}

func codecLabel(c releasename.Codec) string {
	var out []string
	for i, n := range codecNames {
		if c&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

// pinned are labels asserted by hand, independent of labels.json, so an
// UPDATE_GOLDEN run cannot bless a regression on them.
var pinned = []struct {
	name string
	kind releasename.Kind
	want [8]string
}{
	{"Movie_2020_BluRay_x264-GRP", releasename.Movie, [8]string{"BluRay", "GRP", "", "", "", "", "H264", ""}},
	{"Show.S01.720p.HDTV.x264-E02", releasename.Episode, [8]string{"HDTV", "", "", "", "720", "", "H264", ""}},
	{"Show.S01E01.720p.HDTV.x264-1A2B3C4D", releasename.Episode, [8]string{"HDTV", "", "", "", "720", "", "H264", ""}},
	{"Show.S01E01.HDTV.x264-1080p", releasename.Episode, [8]string{"HDTV", "", "", "", "1080", "", "H264", ""}},
	{"Show.S01E01.HS.1080p.BluRay.x264-GRP", releasename.Episode, [8]string{"BluRay", "GRP", "", "", "1080", "", "H264", ""}},
	{"Show.S01E01.DCU.1080p.BluRay.x264-GRP", releasename.Episode, [8]string{"BluRay", "GRP", "", "", "1080", "", "H264", ""}},
	{"Show.S01E01.MY5.1080p.BluRay.x264-GRP", releasename.Episode, [8]string{"BluRay", "GRP", "", "", "1080", "", "H264", ""}},
	{"Show.S01E01.DCU.1080p.WEB-DL.x264-GRP", releasename.Episode, [8]string{"WebDL", "GRP", "DCU", "", "1080", "", "H264", ""}},
	{"Movie.2020.Extended.Cut.1080p.BluRay.x264-GRP", releasename.Movie, [8]string{"BluRay", "GRP", "", "Extended", "1080", "", "H264", ""}},
}

// goldenLabels is testdata/golden/labels.json: per kind, each corpus name's
// label.
type goldenLabels map[string]map[string][8]string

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

// Each arr Quality as the Source labels and heights it stands for: Sonarr's
// by Quality member (Qualities/Quality.cs), Radarr's by QualitySource and
// Modifier with the row's Resolution. A remux is no source, so a remux
// quality stands for BluRay; RAWHD also takes HDTV, since MPEG2Regex, which
// turns an HDTV capture into RAWHD, is not a source step. A Quality's height
// also stands for the heights the arr files under it.
var (
	tvSources   = []releasename.Source{releasename.HDTV, releasename.SDTV, releasename.PDTV, releasename.DSR, releasename.TVRip}
	discSources = []releasename.Source{releasename.BluRay, releasename.BDRip, releasename.BRRip}

	sd   = []releasename.Resolution{releasename.R360p, releasename.R480p, releasename.R540p, releasename.R576p}
	hd   = []releasename.Resolution{releasename.R720p, releasename.R960p}
	fhd  = []releasename.Resolution{releasename.R1080p, releasename.R1440p}
	uhd  = []releasename.Resolution{releasename.R2160p}
	none []releasename.Resolution

	sonarrQualities = map[string]quality{
		"Unknown": {[]releasename.Source{releasename.SourceUnknown}, none, false},
		"SDTV":    {tvSources, sd, false}, "HDTV720p": {tvSources, hd, false}, "HDTV1080p": {tvSources, fhd, false}, "HDTV2160p": {tvSources, uhd, false},
		"RAWHD":     {[]releasename.Source{releasename.RawHD, releasename.HDTV}, fhd, false},
		"WEBDL480p": {[]releasename.Source{releasename.WebDL}, sd, false}, "WEBDL720p": {[]releasename.Source{releasename.WebDL}, hd, false},
		"WEBDL1080p": {[]releasename.Source{releasename.WebDL}, fhd, false}, "WEBDL2160p": {[]releasename.Source{releasename.WebDL}, uhd, false},
		"WEBRip480p": {[]releasename.Source{releasename.WebRip}, sd, false}, "WEBRip720p": {[]releasename.Source{releasename.WebRip}, hd, false},
		"WEBRip1080p": {[]releasename.Source{releasename.WebRip}, fhd, false}, "WEBRip2160p": {[]releasename.Source{releasename.WebRip}, uhd, false},
		"Bluray480p": {discSources, sd[:3], false}, "Bluray576p": {discSources, sd[3:], false}, "Bluray720p": {discSources, hd, false},
		"Bluray1080p": {discSources, fhd, false}, "Bluray2160p": {discSources, uhd, false},
		"Bluray1080pRemux": {discSources, fhd, true}, "Bluray2160pRemux": {discSources, uhd, true},
		"DVD": {[]releasename.Source{releasename.DVDSource}, sd, false},
	}
	radarrSources = map[string][]releasename.Source{
		"UNKNOWN": {releasename.SourceUnknown}, "CAM": {releasename.Cam}, "TELESYNC": {releasename.Telesync}, "TELECINE": {releasename.Telecine}, "WORKPRINT": {releasename.Workprint},
		"TV": tvSources, "TV RAWHD": {releasename.RawHD, releasename.HDTV},
		"DVD": {releasename.DVDSource}, "DVD REMUX": {releasename.DVDR}, "DVD SCREENER": {releasename.Screener}, "DVD REGIONAL": {releasename.Regional},
		"WEBDL": {releasename.WebDL}, "WEBRIP": {releasename.WebRip},
		"BLURAY": discSources, "BLURAY REMUX": discSources, "BLURAY BRDISK": {releasename.BluRay},
	}
	radarrHeights = map[string][]releasename.Resolution{
		"R360p": sd[:1], "R480p": sd[1:2], "R540p": sd[2:3], "R576p": sd[3:], "R720p": hd, "R1080p": fhd, "R2160p": uhd,
	}
)

// quality is what a ParseAndVerifyQuality row's Quality stands for: the
// sources, the heights (none asserts none) and whether it is a Blu-ray remux.
type quality struct {
	sources []releasename.Source
	heights []releasename.Resolution
	remux   bool
}

// qualityAssertion reads the Quality, or Radarr's QualitySource, Resolution
// and Modifier, that a ParseAndVerifyQuality call names; Radarr's helper
// asserts no height for Resolution.Unknown, so asserted is false then.
func qualityAssertion(args []string) (q quality, what string, asserted, known bool) {
	var source, modifier, resolution string
	for _, tok := range args {
		if v, ok := strings.CutPrefix(tok, "Quality."); ok {
			q, known = sonarrQualities[v]
			return q, "Quality." + v, true, known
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
	srcs, known := radarrSources[key]
	q = quality{sources: srcs, heights: radarrHeights[resolution], remux: key == "BLURAY REMUX"}
	return q, "QualitySource." + key, resolution != "Unknown" && resolution != "", known && source != ""
}

// proper is the proper argument of a ParseAndVerifyQuality call: a literal,
// or the case's second argument when the call passes its proper parameter.
func proper(args []string, c fixtureCase) (bool, bool) {
	if len(args) < 3 {
		return false, false
	}
	switch args[2] {
	case "true", "false":
		return args[2] == "true", true
	case "proper":
		return codeBool(c, 1)
	}
	return false, false
}

// codeBool and codeInt read a case argument written as code.
func codeBool(c fixtureCase, i int) (bool, bool) {
	s, ok := code(c, i)
	return s == "true", ok && (s == "true" || s == "false")
}

func codeInt(c fixtureCase, i int) (int, bool) {
	s, ok := code(c, i)
	n, err := strconv.Atoi(s)
	return n, ok && err == nil
}

func code(c fixtureCase, i int) (string, bool) {
	var v struct{ Code string }
	if i >= len(c) || json.Unmarshal(c[i], &v) != nil || v.Code == "" {
		return "", false
	}
	return v.Code, true
}

// arrVersion is the revision number the arrs derive from a name's revision
// tokens: the stated version, else 1, plus 1 on PROPER or REPACK.
func arrVersion(r releasename.Revision) int {
	v := 1
	if r.HasVersion {
		v = int(r.Version)
	}
	if r.Proper || r.Repack {
		v++
	}
	return v
}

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

// fixtureExceptions is testdata/fixture_exceptions.json: per fixture id and
// fact, the case names Parse answers differently on purpose, each with the
// answer it gives instead and why.
type fixtureExceptions map[string]map[string]map[string]struct{ Want, Reason string }

// assertion is one fact a fixture case asserts and the answers that agree.
type assertion struct {
	fact string
	want []string
}

// assertions reads what each case of a fixture method asserts from what its
// body calls; a method it cannot read fails the test, so a new upstream
// method is classified before it counts.
func assertions(t *testing.T, id, method string, body []string, c fixtureCase) []assertion {
	expected := func() string {
		s, ok := c.label()
		if !ok {
			t.Errorf("%s %s: a case whose label is not a string: %s", id, method, c[1])
		}
		return s
	}
	name, _ := c.str(0)
	switch {
	case slices.Contains(formatted, method):
		return nil
	case slices.Contains(body, "ParseAndVerifyQuality"):
		args := body[slices.Index(body, "ParseAndVerifyQuality")+1:]
		q, what, asserted, known := qualityAssertion(args)
		pr, prOK := proper(args, c)
		if !known || !prOK {
			t.Errorf("%s %s: %s or its proper argument has no reading", id, method, what)
			return nil
		}
		out := []assertion{{"source", sourceAnswers(q.sources)}, {"revision", []string{"revision " + strconv.Itoa(map[bool]int{false: 1, true: 2}[pr])}}}
		if asserted {
			out = append(out, assertion{"resolution", heightAnswers(name, q.heights)})
		}
		if q.remux {
			out = append(out, assertion{"remux", []string{"remux true"}})
		}
		return out
	case slices.Contains(body, "result.SourceDetectionSource.Should"):
		return []assertion{detection(body, "result.SourceDetectionSource.Should", "source"), detection(body, "result.ResolutionDetectionSource.Should", "resolution")}
	case slices.Contains(body, "result.Revision.IsRepack.Should"):
		repack, ok1 := codeBool(c, 1)
		v, ok2 := codeInt(c, 2)
		if !ok1 || !ok2 {
			t.Errorf("%s %s: a case whose repack or version is not code", id, method)
			return nil
		}
		return []assertion{{"revision", []string{"revision " + strconv.Itoa(v)}}, {"repack", []string{fmt.Sprintf("repack %t", repack)}}}
	case slices.Contains(body, "result.Revision.Version.Should"):
		v, ok := codeInt(c, 1)
		if !ok {
			t.Errorf("%s %s: a case whose version is not code", id, method)
			return nil
		}
		return []assertion{{"revision", []string{"revision " + strconv.Itoa(v)}}}
	case slices.Contains(body, "Parser.ReleaseGroupParser.ParseReleaseGroup"):
		return []assertion{{"group", []string{"group " + expected()}}}
	case slices.Contains(body, "parsed.Edition.Should"):
		return []assertion{{"edition", []string{"edition " + expected()}}}
	}
	t.Errorf("%s %s: asserts nothing TestFixtureAssertions reads; classify it", id, method)
	return nil
}

// detection reads a detection-source assertion: Name asks for a fact the
// name states, Unknown and Extension for none.
func detection(body []string, call, fact string) assertion {
	i := slices.Index(body, call)
	for _, tok := range body[i+1:] {
		switch tok {
		case "QualityDetectionSource.Name":
			return assertion{"named " + fact, []string{"named " + fact}}
		case "QualityDetectionSource.Unknown", "QualityDetectionSource.Extension":
			return assertion{"named " + fact, []string{fact + " none"}}
		}
	}
	return assertion{"named " + fact, []string{"unread detection"}}
}

func sourceAnswers(srcs []releasename.Source) []string {
	var out []string
	for _, s := range srcs {
		out = append(out, "source "+sourceNames[s])
	}
	return out
}

// heightAnswers are the heights a quality row agrees with: one of its
// Quality's, or none; a name that spells one of those heights itself agrees
// only with that height.
func heightAnswers(name string, heights []releasename.Resolution) []string {
	lower := strings.ToLower(spacedName(name))
	for _, h := range heights {
		if heightSpelled[h].MatchString(lower) {
			return []string{"resolution " + strconv.Itoa(int(h))}
		}
	}
	out := []string{"resolution none"}
	for _, h := range heights {
		out = append(out, "resolution "+strconv.Itoa(int(h)))
	}
	return out
}

// heightSpelled matches each height with its p and no decimal digit beside
// it, by the standard library, so the oracle shares no code with the reader.
var heightSpelled = func() map[releasename.Resolution]*regexp.Regexp {
	m := map[releasename.Resolution]*regexp.Regexp{}
	for _, h := range allHeights {
		m[h] = regexp.MustCompile(`(?:^|[^\p{Nd}])` + strconv.Itoa(int(h)) + `p(?:[^\p{Nd}]|$)`)
	}
	return m
}()

// formatsItsNames reports whether body assigns string.Format's result to a
// variable (var X = string.Format) and passes X to the parser with no other
// mention of X between: the projection keeps no operators, so a read (X or
// X.Member) and a write look alike, and both are refused.
func formatsItsNames(body []string) bool {
	for i := 0; i+2 < len(body); i++ {
		if body[i] != "var" || body[i+2] != "string.Format" {
			continue
		}
		v := body[i+1]
		for j := i + 3; j+1 < len(body) && body[j] != v && !strings.HasPrefix(body[j], v+"."); j++ {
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
		{name: "a member of the formatted name read before the parse", files: map[string]fixtureFile{
			"quality/episode": {Methods: []fixtureMethod{{Name: formatted[0], Body: []string{"var", "title", "string.Format", "title.Length.Should", ".BeGreaterThan", "ParseAndVerifyQuality", "title", "quality"}}}},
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

// TestFixtureAssertions checks Parse against the facts the arrs' own tests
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
					as := assertions(t, id, m.Name, m.Body, c)
					name, ok := c.str(0)
					if len(as) > 0 && !ok {
						t.Errorf("%s: a case whose first argument is not a name", m.Name)
						continue
					}
					for _, a := range as {
						got := fixtureAnswer(name, kind, a.fact)
						if e, listed := except[id][a.fact][name]; listed {
							used[id+" "+a.fact+" "+name] = true
							if got != e.Want {
								t.Errorf("%s %q: Parse gives %s, the exception says %s (%s)", m.Name, name, got, e.Want, e.Reason)
							}
							if slices.Contains(a.want, e.Want) {
								t.Errorf("%s %q: the %s exception agrees with upstream's %v; drop it", m.Name, name, a.fact, a.want)
							}
							continue
						}
						if !slices.Contains(a.want, got) {
							t.Errorf("%s %q: Parse gives %s, upstream asserts %v", m.Name, name, got, a.want)
						}
					}
				}
			}
		})
	}
	for id, facts := range except {
		for fact, names := range facts {
			for name := range names {
				if !used[id+" "+fact+" "+name] {
					t.Errorf("exception %s %s %q matches no fixture case", id, fact, name)
				}
			}
		}
	}
}

func fixtureAnswer(name string, k releasename.Kind, fact string) string {
	p := Parse(name, k)
	switch fact {
	case "group":
		return "group " + p.Group
	case "edition":
		return "edition " + firstEdition(spacedName(name))
	case "named source":
		if p.Source == releasename.SourceUnknown {
			return "source none"
		}
		return "named source"
	case "named resolution":
		if p.Resolution == 0 {
			return "resolution none"
		}
		return "named resolution"
	case "resolution":
		if p.Resolution == 0 {
			return "resolution none"
		}
		return "resolution " + strconv.Itoa(int(p.Resolution))
	case "revision":
		return "revision " + strconv.Itoa(arrVersion(p.Revision))
	case "repack":
		return fmt.Sprintf("repack %t", p.Revision.Repack)
	case "remux":
		return fmt.Sprintf("remux %t", p.Remux)
	}
	return "source " + sourceNames[p.Source]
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

func TestCutSkipsOnlyTheGroup(t *testing.T) {
	cases := []struct {
		name, group string
		want        releasename.Cut
		kind        releasename.Kind
	}{
		{"[Group] Show.S02E03.Extended.Cut.1080p.BluRay", "Group", releasename.CutExtended, releasename.Episode},
		{"[Group] Show - 03 [Uncut] [1080p]", "Group", releasename.CutUncut, releasename.Episode},
		{"Show.S02E03.Extended.Cut.1080p.BluRay.x264-UNCUT", "UNCUT", releasename.CutExtended, releasename.Episode},
		{"Show.S02E03.1080p.BluRay.x264-UNCUT", "UNCUT", 0, releasename.Episode},
		{"[Uncut] Show - 03 [1080p]", "Uncut", 0, releasename.Episode},
		{"[Final] Show - 03 [Final.Cut] [1080p]", "Final", releasename.CutFinal, releasename.Episode},
		{"[Extended]Uncut Show - 03 [1080p]", "Extended", releasename.CutUncut, releasename.Episode},
		{"Show.S02E03.1080p.BluRay.x264.Extended.Cut-UNCUT", "UNCUT", releasename.CutExtended, releasename.Episode},
		{"[myUncut.example] [Uncut] Show - 03 [1080p]", "Uncut", 0, releasename.Episode},
		{"[Uncut_Team] Show - 03 [Extended.Cut] [1080p]", "Uncut_Team", releasename.CutExtended, releasename.Episode},
		{"Movie.2020.1080p.BluRay.[Tigole].Extended.Cut", "Tigole", releasename.CutExtended, releasename.Movie},
		{"Movie.2020.1080p.BluRay.x264-Cut.Final.Cut", "Cut", releasename.CutFinal, releasename.Movie},
		{"Movie.2020.1080p.BluRay.x264-GRP.ExtendedGRP", "GRP", 0, releasename.Movie},
		{"Show.S02E03.1080p.BluRay.x264-Final.Cut.Final", "Final", 0, releasename.Episode},
		{"      [Uncut] Show - 03 [1080p]", "Uncut", 0, releasename.Episode},
		{"Show.S01E01.1080p.BluRay.x264-ExtendedQxR.mkv", "QxR", 0, releasename.Episode},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := Parse(c.name, c.kind)
			if p.Group != c.group {
				t.Errorf("group %q, want %q", p.Group, c.group)
			}
			if p.Cut != c.want {
				t.Errorf("cut %q, want %q", cutLabel(p.Cut), cutLabel(c.want))
			}
		})
	}
}

func TestGroupIsWhereTheReaderFoundIt(t *testing.T) {
	cases := []struct {
		name   string
		kind   releasename.Kind
		lo, hi int
	}{
		{"[Uncut.example] [Uncut.example] Show - 03 [1080p]", releasename.Episode, 17, 30},
		{"Movie.2020.1080p.BluRay.x264-Cut.Final.Cut", releasename.Movie, 29, 32},
		{"GRP.S01E01.720p.HDTV-GRP [rarbg]", releasename.Episode, 21, 24},
		{"Show.S01E01.720p.HDTV-GRP-RP", releasename.Episode, 22, 25},
		{"Show.S01E01.720p.HDTV-GRP-RP[rarbg]\n.mkv", releasename.Episode, 22, 25},
		{"Name.QxR.[Joy]", releasename.Episode, 10, 13},
		{"Name.QxR.[Joy]", releasename.Movie, 5, 8},
		{"Show.S01E01.720p.HDTV-123", releasename.Episode, 25, 25},
		{"Show.S01E01.720p.HDTV-deadbeef", releasename.Episode, 30, 30},
		{"  [Joy] Show.S01E01.1080p.mkv", releasename.Episode, 3, 6},
		{"Movie.2020.1080p.BluRay", releasename.Movie, 23, 23},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, at := kindTablesOf(c.kind).group(c.name); at != (byteRange{c.lo, c.hi}) {
				t.Errorf("group at %v, want [%d,%d)", at, c.lo, c.hi)
			}
		})
	}
	for _, name := range goldenNames(t) {
		for _, k := range []releasename.Kind{releasename.Episode, releasename.Movie} {
			g, at := kindTablesOf(k).group(name)
			if g == "" && at != (byteRange{len(name), len(name)}) || g != "" && name[at.lo:at.hi] != g {
				t.Errorf("%q kind %d: group %q at %v", name, k, g, at)
			}
		}
	}
}

func TestCaptureOfNoGroup(t *testing.T) {
	w := newWorking("abc")
	for _, c := range []struct {
		m []int
		i int
	}{{[]int{0, 3}, -1}, {[]int{0, 3, -1, -1}, 1}, {[]int{0, 3, 1, 1}, 1}} {
		if g, at := w.capture(c.m, c.i); g != "" || at != (byteRange{3, 3}) {
			t.Errorf("capture(%v, %d) = %q at %v, want none", c.m, c.i, g, at)
		}
	}
}

func kindTablesOf(k releasename.Kind) *kindTables {
	if k == releasename.Movie {
		return &tables().movie
	}
	return &tables().episode
}

func firstEdition(s string) string {
	if e := tables().editions(s, byteRange{len(s), len(s)}); len(e) > 0 {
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
		got := tables().editions(s, byteRange{len(s), len(s)})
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
// that table's last match, and falls back to a remux token spelled with BD
// or UHD and the other source table's first match.
func TestSourceOfSeveralLabels(t *testing.T) {
	for _, k := range []releasename.Kind{releasename.Episode, releasename.Movie} {
		for name, want := range map[string]releasename.Source{
			"Title.Raw-HD.WEB-DL-GRP": releasename.RawHD,
			"Title.HDTV.WEB-DL-GRP":   releasename.WebDL,
			"Title.WEB-DL.HDTV-GRP":   releasename.HDTV,
			"Title.HD-TV.SD-TV-GRP":   releasename.HDTV,
			"Title.Remux-GRP":         releasename.SourceUnknown,
			"Title.BDRemux.HDTV-GRP":  releasename.HDTV,
			"Title.BDRemux.HD-TV-GRP": releasename.BluRay,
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
		if r := p.Resolution; r != 0 && !slices.Contains(allHeights, r) {
			t.Errorf("resolution %d outside the set", r)
		}
		if p.Revision.Version > 9 || p.Revision.Version > 0 && !p.Revision.HasVersion {
			t.Errorf("revision %+v: a version that is no digit", p.Revision)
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
