// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package extract

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// donor holds each shape a Sonarr donor file uses, with values as the C#
// specification defines them, beside text Parse must skip.
const donor = "using System;\n" + // line 1
	"// static readonly Regex InLineComment = new Regex(@\"no\");\n" +
	"/* static readonly Regex InBlock = new Regex(@\"no\"); */\n" +
	"public static class Parser\n" +
	"{\n" + // line 5
	"    void M() { var s = $\"a {F(\"}\")} \\\"b\\\"\"; var v = $@\"c \"\"{x}\"\"\"; }\n" +
	"    private static readonly Regex Verbatim = new Regex(@\"a\"\"b\\d+\", RegexOptions.IgnoreCase | RegexOptions.Compiled);\n" +
	"    private static readonly Regex Regular = new Regex(\"t\\t\\\"q\\\"\\u00e0\\\\d\");\n" +
	"    private static readonly RegexReplace Replace = new RegexReplace(@\"x(?<n>\\d)\", \"${n}-$1$$\", RegexOptions.None);\n" +
	"    private static readonly RegexReplace Empty = new RegexReplace(@\"y\", string.Empty, RegexOptions.IgnoreCase);\n" + // line 10
	"    private static readonly Regex[] Many = new[]\n" +
	"        {\n" +
	"            new Regex(@\"one\"),\n" +
	"            new (@\"two\", RegexOptions.IgnorePatternWhitespace)\n" +
	"        };\n" + // line 15
	"    private static readonly string[] Numbers = new[] { \"zero\", \"one\" };\n" +
	"    private static readonly Dictionary<string, int> Map = new(StringComparer.OrdinalIgnoreCase) { { \"a\", 1 }, { \"b\", 2 } };\n" +
	"    private static readonly Dictionary<string, int> Months = new()\n" +
	"        {\n" +
	"            { \"jan\", 1 },\n" + // line 20
	"            { \"feb\", Two },\n" +
	"        };\n" +
	"}\n"

func TestParse(t *testing.T) {
	got, err := Parse([]byte(donor))
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	want := map[string]Decl{
		"Verbatim": {Line: 7, Regexes: []Regex{{Pattern: `a"b\d+`, Options: []string{"IgnoreCase", "Compiled"}, Line: 7}}},
		"Regular":  {Line: 8, Regexes: []Regex{{Pattern: "t\t\"q\"\u00e0\\d", Line: 8}}},
		"Replace":  {Line: 9, Regexes: []Regex{{Pattern: `x(?<n>\d)`, Replacement: str("${n}-$1$$"), Options: []string{"None"}, Line: 9}}},
		"Empty":    {Line: 10, Regexes: []Regex{{Pattern: "y", Replacement: str(""), Options: []string{"IgnoreCase"}, Line: 10}}},
		"Many":     {Line: 11, Regexes: []Regex{{Pattern: "one", Line: 13}, {Pattern: "two", Options: []string{"IgnorePatternWhitespace"}, Line: 14}}},
		"Numbers":  {Line: 16, Strings: []string{"zero", "one"}},
		"Map":      {Line: 17, Strings: []string{"a", "b"}, Values: []string{"1", "2"}, Dict: true, Fold: true},
		"Months":   {Line: 18, Strings: []string{"jan", "feb"}, Values: []string{"1", "Two"}, Dict: true},
	}
	if len(got) != len(want) {
		t.Errorf("declarations %v, want %d", slices.Sorted(maps.Keys(got)), len(want))
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s: missing", name)
			continue
		}
		if g.Line != w.Line || !slices.Equal(g.Strings, w.Strings) || !slices.Equal(g.Values, w.Values) || g.Dict != w.Dict || g.Fold != w.Fold || !slices.EqualFunc(g.Regexes, w.Regexes, sameRegex) {
			t.Errorf("%s: got %+v, want %+v", name, g, w)
		}
	}
}

func sameRegex(a, b Regex) bool {
	return a.Pattern == b.Pattern && a.Line == b.Line && slices.Equal(a.Options, b.Options) &&
		(a.Replacement == nil) == (b.Replacement == nil) && (a.Replacement == nil || *a.Replacement == *b.Replacement)
}

// TestParseRefuses: a declaration of a read type the table cannot express
// is an error, never skipped.
func TestParseRefuses(t *testing.T) {
	for name, src := range map[string]string{
		"pattern variable":  `static readonly Regex R = new Regex(Pattern);`,
		"evaluator":         `static readonly RegexReplace R = new RegexReplace(@"x", m => "y", RegexOptions.None);`,
		"match timeout":     `static readonly Regex R = new Regex(@"x", RegexOptions.None, TimeSpan.FromSeconds(1));`,
		"options variable":  `static readonly Regex R = new Regex(@"x", Options);`,
		"no new":            `static readonly string[] R = Other;`,
		"open verbatim":     `static readonly Regex R = new Regex(@"x);`,
		"declared twice":    `static readonly Regex R = new Regex(@"x"); static readonly Regex R = new Regex(@"y");`,
		"unknown escape":    `static readonly Regex R = new Regex("\q");`,
		"mixed array items": `static readonly string[] R = new[] { "a", new Regex(@"b") };`,
		"derived array":     `static readonly Regex[] R = new DerivedRegex[] { new Regex(@"b") };`,
		"string array type": `static readonly Regex[] R = new string[] { new Regex(@"b") };`,
		"replace array":     `static readonly Regex[] R = new RegexReplace[] { new Regex(@"b") };`,
		"seeded dictionary": `static readonly Dictionary<string, int> R = new (Existing) { { "a", 1 } };`,
		"other comparer":    `static readonly Dictionary<string, int> R = new (StringComparer.Ordinal) { { "a", 1 } };`,
		"entry without ,":   `static readonly Dictionary<string, int> R = new () { { "a" } };`,
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: Parse accepted %s", name, src)
		}
	}
}

// TestRenderRefuses: Render writes only the options and template forms the
// reader runs.
func TestRenderRefuses(t *testing.T) {
	render := func(r Regex) error {
		_, err := Render(&Table{
			Decls:  map[string]map[string]Decl{"P.cs": {"R": {Name: "R", Regexes: []Regex{r}}}},
			Var:    "tbl",
			Set:    "SetX",
			Commit: "c0",
			Fields: []Field{{Go: "f", File: "P.cs", Decl: "R", Shape: One}},
		})
		return err
	}
	tmpl := func(s string) Regex { return Regex{Pattern: "x", Replacement: &s} }
	for name, r := range map[string]Regex{
		"Multiline":     {Pattern: "x", Options: []string{"Multiline"}},
		"$+":            tmpl("a$+"),
		"$`":            tmpl("$`"),
		"${unclosed":    tmpl("${n"),
		"${not-a-name}": tmpl("${a-b}"),
	} {
		if err := render(r); err == nil {
			t.Errorf("%s: Render accepted %+v", name, r)
		}
	}
	for name, r := range map[string]Regex{
		"IgnoreCase":    {Pattern: "x", Options: []string{"IgnoreCase", "Compiled"}},
		"named, number": tmpl("${n}-$1$$"),
		"literal":       tmpl("plain"),
	} {
		if err := render(r); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestRender writes the table's set, and a pattern as a raw string with its
// donor line.
func TestRender(t *testing.T) {
	out, err := Render(&Table{
		Decls:  map[string]map[string]Decl{"P.cs": {"R": {Name: "R", Line: 3, Regexes: []Regex{{Pattern: `a"b\d`, Line: 3}}}}},
		Var:    "tbl",
		Set:    "SetX",
		Commit: "c0",
		Fields: []Field{{Go: "f", File: "P.cs", Decl: "R", Shape: One}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"set:    SetX,", "f: pattern{line: 3, expr: `a\"b\\d`},"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %s:\n%s", want, out)
		}
	}
}

// TestRenderDictionaries: an ordinal dictionary of decimal int literals
// renders as a map, an OrdinalIgnoreCase one only as its keys, which the
// reader lower-cases; each refuses the other's shape.
func TestRenderDictionaries(t *testing.T) {
	render := func(d Decl, shape Shape) (string, error) {
		out, err := Render(&Table{
			Decls:  map[string]map[string]Decl{"P.cs": {"R": d}},
			Var:    "tbl",
			Set:    "SetX",
			Commit: "c0",
			Fields: []Field{{Go: "f", File: "P.cs", Decl: "R", Shape: shape}},
		})
		return string(out), err
	}
	months := Decl{Strings: []string{"jan", "feb"}, Values: []string{"1", "2"}, Dict: true}
	folded := Decl{Strings: []string{".mkv"}, Values: []string{"Quality.Unknown"}, Dict: true, Fold: true}
	for d, want := range map[*Decl]string{&months: `f: map[string]int{"jan": 1, "feb": 2},`, &folded: `f: []string{".mkv"},`} {
		shape := IntMap
		if d.Fold {
			shape = Strings
		}
		if out, err := render(*d, shape); err != nil || !strings.Contains(out, want) {
			t.Errorf("%+v: %v, output lacks %s:\n%s", *d, err, want, out)
		}
	}
	for name, tc := range map[string]struct {
		d     Decl
		shape Shape
	}{
		"folded as a map":     {folded, IntMap},
		"ordinal as keys":     {months, Strings},
		"a name as the value": {Decl{Strings: []string{"jan"}, Values: []string{"One"}, Dict: true}, IntMap},
		"a padded int":        {Decl{Strings: []string{"jan"}, Values: []string{"01"}, Dict: true}, IntMap},
	} {
		if _, err := render(tc.d, tc.shape); err == nil {
			t.Errorf("%s: Render accepted it", name)
		}
	}
}

// TestRenderMarked writes a report pattern's marked copy with its sites, and
// refuses one compiled with IgnorePatternWhitespace.
func TestRenderMarked(t *testing.T) {
	render := func(opts ...string) (string, error) {
		out, err := Render(&Table{
			Decls:   map[string]map[string]Decl{"P.cs": {"R": {Name: "R", Regexes: []Regex{{Pattern: `S(?<season>\d)`, Line: 3, Options: opts}}}}},
			Var:     "tbl",
			Set:     "SetX",
			Commit:  "c0",
			Markers: map[string]string{`S(?<season>\d)`: `«S»(?<season>\d)`},
			Numbers: []string{"season"},
			Fields:  []Field{{Go: "f", File: "P.cs", Decl: "R", Shape: ManyMarked}},
		})
		return string(out), err
	}
	out, err := render("IgnoreCase")
	if err != nil {
		t.Fatal(err)
	}
	if want := "marked: `(?<_m0>S)(?<season>\\d)`, spells: []string{\"\"}, sites: []site{{group: \"season\", chain: []int{0}}}"; !strings.Contains(out, want) {
		t.Errorf("output lacks %s:\n%s", want, out)
	}
	if _, err := render("IgnorePatternWhitespace"); err == nil {
		t.Error("a marked pattern with IgnorePatternWhitespace was accepted")
	}
}
