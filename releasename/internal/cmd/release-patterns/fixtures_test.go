package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestExtractFixture(t *testing.T) {
	const src = `using FluentAssertions;
using NUnit.Framework;

public class F
{
    [TestCase("Movie (2020) [Group]", "Group")]
    [TestCase(@"C:\Movies\Movie ""Cut"".mkv",
              null)]
    [TestCase("Movie \u00EB", "\u00EB")]
    [TestCase(")", ",")]
    [Test]
    public void should_parse_group(string title, string expected)
    {
        Parser.ParseReleaseGroup(title).Should().Be(expected);
    }

    [Test]
    public void no_cases()
    {
        Parser.Other();
    }
}

static class Parser
{
    public static string ParseReleaseGroup(string title) => title;
    public static void Other() { }
}`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 1 || methods[0].Name != "should_parse_group" {
		t.Fatalf("methods = %+v, want should_parse_group alone", methods)
	}
	m := methods[0]
	if want := []string{"Parser.ParseReleaseGroup", "title", ".Should", ".Be", "expected"}; !slices.Equal(m.Body, want) {
		t.Errorf("body = %q, want %q", m.Body, want)
	}
	var got []string
	for _, c := range m.Cases {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(b))
	}
	want := []string{
		`["Movie (2020) [Group]","Group"]`,
		`["C:\\Movies\\Movie \"Cut\".mkv",null]`,
		`["Movie ë","ë"]`,
		`[")",","]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("cases = %q, want %q", got, want)
	}
}

// rows renders a method's cases as JSON, one string a case.
func rows(t *testing.T, m fixtureMethod) []string {
	t.Helper()
	var out []string
	for _, c := range m.Cases {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

// TestExtractFixtureMembers: each attribute spelling NUnit reads as its test
// case attribute marks the member right after it, whatever its modifiers,
// and the rows of one method never reach the next.
func TestExtractFixtureMembers(t *testing.T) {
	const src = `namespace Arr.Test;

using NUnit.Framework; using FluentAssertions;

[TestFixture]
public class F
{
    private static readonly int[] Unused = { 1, 2 };

    [TestCase("a", new int[] { 1, 2 })]
    [TestCaseAttribute("b", 'x')]
    [NUnit.Framework.TestCase("c", -1)]
    [global::NUnit.Framework.TestCaseAttribute("d", null)]
    [method: TestCase("e", Quality.Bluray720p), Category("parser")]
    [@TestCaseAttribute("f", true)]
    [Test]
    [Description("rows")]
    public void first(string title, object expected)
    {
        Parser.Parse(title).Should().Be(expected);
    }

    public void second()
    {
        Parser.Other();
    }

    public class Nested
    {
        [TestCase("g")]
        public static void third(string title) => throw null;
    }
}

public enum Quality { Bluray720p }

static class Parser
{
    public static object Parse(string title) => title;
    public static void Other() { }
    public static void Third(string title) { }
}
`
	_, err := extractFixture([]byte(src))
	if err == nil || err.Error() != "line 31: test cases on a member that is not a method of the form read" {
		t.Errorf("an expression-bodied test method: %v", err)
	}
	methods, err := extractFixture([]byte(strings.Replace(src, "=> throw null;", "{ Parser.Third(title); }", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 || methods[0].Name != "first" || methods[1].Name != "third" {
		t.Fatalf("methods = %+v, want first and third", methods)
	}
	want := []string{
		`["a",{"code":"new int[] { 1, 2 }"}]`,
		`["b",{"code":"'x'"}]`,
		`["c",{"code":"-1"}]`,
		`["d",null]`,
		`["e",{"code":"Quality.Bluray720p"}]`,
		`["f",{"code":"true"}]`,
	}
	if got := rows(t, methods[0]); !slices.Equal(got, want) {
		t.Errorf("first's cases = %q, want %q", got, want)
	}
	if got := rows(t, methods[1]); !slices.Equal(got, []string{`["g"]`}) {
		t.Errorf("third's cases = %q", got)
	}
	if want := []string{"Parser.Parse", "title", ".Should", ".Be", "expected"}; !slices.Equal(methods[0].Body, want) {
		t.Errorf("first's body = %q, want %q", methods[0].Body, want)
	}
}

// TestExtractFixtureSources: a TestCaseSource names a static object[] field
// of its method's type whose elements are new object[] rows, each argument a
// string literal for a string parameter or Type.Member for a parameter of an
// upstream value type; the rows join the method's own, and two methods may
// share one.
func TestExtractFixtureSources(t *testing.T) {
	const src = `using NUnit.Framework;
using NzbDrone.Core.Qualities;

[TestFixture]
[Parallelizable]
public class F
{
    public static object[] Pairs =
    {
        new object[] { "SD TV", Quality.SDTV },
        new object[] { "480p WEB-DL",  Quality.WEBDL480p },
    };

    private static readonly object[] Singles = { new object[] { Quality.SDTV }, new object[] { Quality.DVD, }, };

    public static object[] Defaults = { new object[] { "x", Quality.SDTV, Modifier.NONE } };

    public static object[] Names = { new object[] { "a", "b" } };

    private readonly string _prefix = "My series";

    [SetUp]
    public void Setup() { }

    [Test]
    [TestCaseSource(nameof(Pairs))]
    public void pairs(string title, Quality quality)
    {
        var name = string.Format("{0} {1}", _prefix, title);
    }

    [TestCaseSource("Pairs")]
    public void pairs_again(string title, Quality quality) { Parse(title); }

    [TestCaseSource("Singles")]
    public void singles(Quality quality) { Parse(quality); }

    [TestCaseSource(nameof(Defaults))]
    public void defaults(string title, Quality quality, Modifier modifier = Modifier.REMUX) { Parse(title); }

    [global::NUnit.Framework.TestCase("x", "y")]
    [TestCaseSource(nameof(Names))]
    public void names(string title, string expected) { Parse(title); }

    private void Parse(object value) { }
}
`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	pairs := []string{`["SD TV",{"code":"Quality.SDTV"}]`, `["480p WEB-DL",{"code":"Quality.WEBDL480p"}]`}
	want := map[string][]string{
		"pairs":       pairs,
		"pairs_again": pairs,
		"singles":     {`[{"code":"Quality.SDTV"}]`, `[{"code":"Quality.DVD"}]`},
		"defaults":    {`["x",{"code":"Quality.SDTV"},{"code":"Modifier.NONE"}]`},
		"names":       {`["x","y"]`, `["a","b"]`},
	}
	var names []string
	for _, m := range methods {
		names = append(names, m.Name)
	}
	if !slices.Equal(names, []string{"pairs", "pairs_again", "singles", "defaults", "names"}) {
		t.Fatalf("methods %q, want pairs, pairs_again, singles, defaults and names", names)
	}
	for _, m := range methods {
		if got := rows(t, m); !slices.Equal(got, want[m.Name]) {
			t.Errorf("%s's cases = %q, want %q", m.Name, got, want[m.Name])
		}
	}
}

// TestExtractFixtureTypes: an index after a field's initializer is no
// member, and a comparison or a negative number in an argument is code.
func TestExtractFixtureTypes(t *testing.T) {
	const src = `using NUnit.Framework;

public class F
{
    private const int Max = 3;

    private static readonly string Kept = new[] { "x" }[0];

    [TestCase("b", Max == 3)]
    public void m(string a, bool b) { Parse(a); }

    [TestCase("c", -1)]
    public void n(string a, int b) { Parse(a); }

    private void Parse(string s) { }
}
`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 {
		t.Fatalf("methods = %+v", methods)
	}
	if got := [][]string{rows(t, methods[0]), rows(t, methods[1])}; !slices.Equal(got[0], []string{`["b",{"code":"Max == 3"}]`}) || !slices.Equal(got[1], []string{`["c",{"code":"-1"}]`}) {
		t.Errorf("cases = %q", got)
	}
}

// TestExtractFixtureRefuses: a file whose test cases the reader cannot read
// whole, or that holds a producer of cases it cannot see, is refused with a
// line and fixed words.
func TestExtractFixtureRefuses(t *testing.T) {
	method := func(attrs, head string) string {
		return "public class F\n{\n    " + attrs + "\n    " + head + "\n    {\n        Parser.Parse(a);\n    }\n}\n"
	}
	const void = "public void m(string a)"
	cases := []struct{ name, src, want string }{
		{"rows with no method", "public class F\n{\n    [TestCase(\"a\")]\n}\n", "line 4: attributes with no member after them"},
		{"rows at the end of the file", `[TestCase("a")]`, "line 1: attributes with no member after them"},
		{"rows before a lone semicolon", "public class F\n{\n    [TestCase(\"a\")]\n    ;\n}\n", "line 4: test cases with no method after them"},
		{"concatenated argument", method(`[TestCase("a" + "b")]`, void), "line 3: a test case argument is not one literal"},
		{"a named string argument", method(`[TestCase("a", Description = "b")]`, void), "line 3: a named test case property is not read"},
		{"an interpolated argument", method(`[TestCase($"a{b}")]`, void), "line 3: a test case argument is not one literal"},
		{"a generic argument", method(`[TestCase(typeof(List<int>))]`, void), "line 3: a test case argument holding < is not read"},
		{"an empty argument", method(`[TestCase("a",)]`, void), "line 3: an empty test case argument"},
		{"unterminated attribute", `[TestCase("a"`, "line 1: an unterminated attribute list"},
		{"unterminated body", `public class F { [TestCase("a")] public void m() { x`, "line 1: an unterminated block"},
		{"a verbatim TestCase", method(`[@TestCase("a")]`, void), "line 3: an attribute that names TestCase in a form that is not read"},
		{"a verbatim TestCaseSource", method(`[@TestCaseSource(nameof(Cases))]`, void), "line 3: an attribute that names TestCase in a form that is not read"},
		{"a qualification NUnit does not use", method(`[Framework.TestCase("a")]`, void), "line 3: an attribute that names TestCase in a form that is not read"},
		{"an alias", "using TC = NUnit.Framework.TestCaseAttribute;\n" + method(`[TC("a")]`, void), "line 1: a using alias in a fixture file is not read"},
		{"Theory", method(`[Theory]`, void), "line 3: an attribute that makes test cases the reader cannot see"},
		{"Combinatorial with a test case", method(`[TestCase("a")] [Combinatorial]`, void), "line 3: an attribute that makes test cases the reader cannot see"},
		{"a Values parameter", method(`[Test]`, `public void m([Values("a", "b")] string a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a Values parameter beside a test case", method(`[TestCase("a")]`, `public void m(string a, [ValuesAttribute(1, 2)] int b)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a Random parameter on a helper", method(``, `private void m([Random(1, 9, 3)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"another attribute on a test case method", method(`[TestCase("a")] [SetCulture("en-US")]`, void), "line 3: an attribute on a test case method is not read"},
		{"a tuple return", method(`[TestCase("a")]`, "public (int, int) m(string a)"), "line 4: test cases on a member that is not a method of the form read"},
		{"a test case method that returns a value", method(`[TestCase("a")]`, "public int m(string a)"), "line 4: test cases on a method that is not a plain void method"},
		{"an async void test case method", method(`[TestCase("a")]`, "public async void m(string a)"), "line 4: test cases on a method that is not a plain void method"},
		{"an async test case method", method(`[TestCase("a")]`, "public async Task m(string a)"), "line 4: test cases on a method that is not a plain void method"},
		{"a test case method that returns a Task", method(`[TestCase("a")]`, "public Task m(string a)"), "line 4: test cases on a method that is not a plain void method"},
		{"a test case method that returns a Task of a value", method(`[TestCase("a")]`, "public async Task<int> m(string a)"), "line 4: test cases on a method that is not a plain void method"},
		{"a generic method", method(`[TestCase("a")]`, "public void m<T>(string a)"), "line 4: test cases on a member that is not a method of the form read"},
		{"a constraint after the parameters", method(`[TestCase("a")]`, "public void m(string a) where T : class"), "line 4: test cases on a member that is not a method of the form read"},
		{"a test case on a property", method(`[TestCase("a")]`, "public int P"), "line 4: test cases on a member that is not a method of the form read"},
		{"a test case on a parameter", method(``, `public void m([TestCase("a")] string a)`), "line 4: a test case attribute on a parameter is not read"},
		{"conditional compilation", "#if DEBUG\nstatic void Log() { }\n#endif\n" + method(`[TestCase("a")]`, void), "line 1: conditional compilation is not read"},
		{"a } that closes nothing", "}", "line 1: a } that closes no block"},
		{"a source in another type", method(`[TestCaseSource(typeof(Sources), nameof(Sources.Cases))]`, void), "line 3: a test case source that is not read"},
		{"a source with a qualified name", method(`[TestCaseSource(nameof(Other.Cases))]`, void), "line 3: a test case source that is not read"},
		{"a named test case property", method(`[TestCase("a", ExpectedResult = true)]`, void), "line 3: a named test case property is not read"},
		{"a Values parameter after another list", method(`[Test]`, `public void m([NotNull][Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a global TestCaseSource outside NUnit", method(`[global::TestCaseSource("Cases")]`, void), "line 3: an attribute that names TestCase in a form that is not read"},
		{"a Values parameter of a method named async", method(`[Test]`, `public void async([Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a Values parameter after a tuple return", method(`[Test]`, `public (int, int) m([Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a top-level statement", "System.Console.WriteLine(\"setup\");\n" + method(`[TestCase("a")]`, void), "line 1: a statement or member outside a type"},
		{"a test method outside every type", "using NUnit.Framework;\n[TestCase(\"a\")]\nvoid m(string a) { }\n", "line 3: a statement or member outside a type"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := extractFixture([]byte(c.src))
			if err == nil || err.Error() != c.want {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// sourceFile is a fixture file whose type F holds members, which start at
// line 5, then the method m with params that a TestCaseSource of Cases marks.
func sourceFile(members, params string) string {
	return "using NUnit.Framework;\n[TestFixture]\npublic class F\n{\n    " + members + "\n    [TestCaseSource(nameof(Cases))]\n    public void m(" + params + ") { }\n}\n"
}

// TestExtractFixtureRefusesSources: a source is read only when the file
// alone decides its rows. A file whose type could run other code while
// NUnit reads the field, a row NUnit would not pass as written, and a source
// the file mentions again are refused with a line and fixed words.
func TestExtractFixtureRefusesSources(t *testing.T) {
	const cases = `static object[] Cases = { new object[] { "a" } };`
	cases2 := func(more string) string { return cases + "\n    " + more }
	const otherStatic = "a test case source whose type has another static member"
	const mention = "a test case source named outside its declaration"
	const element = "a test case source element that is not new object[] { ... }"
	const argument = "a test case source argument in a form its parameter's type does not admit"
	const param = "a test case source method parameter that is not read"
	const unmodeled = "a test case source in a file with an attribute the reader does not model"
	for _, c := range []struct{ name, src, want string }{
		{"a source the file does not declare", sourceFile(`private void Parse() { }`, "string a"), "line 6: a test case source that is not one static object[] field of its type"},
		{"a source that is not static", sourceFile(`public object[] Cases = { new object[] { "a" } };`, "string a"), "line 6: a test case source that is not one static object[] field of its type"},
		{"a source that joins another array", sourceFile(`static object[] Cases = new object[] { new object[] { "a" } }.Concat(More).ToArray();`, "string a"), "line 6: a test case source whose initializer is not one array"},
		{"an empty source element", sourceFile(`static object[] Cases = { , };`, "string a"), "line 6: an empty test case source element"},
		{"a source of a partial type", "using NUnit.Framework;\npublic partial class F\n{\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\npublic partial class F\n{\n    static object[] Cases = { new object[] { \"a\" } };\n}\n", "line 4: a test case source of a partial type"},
		{"a source of a generic type", "using NUnit.Framework;\npublic class F<T>\n{\n    static object[] Cases = { new object[] { \"a\" } };\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 5: a test case source of a generic type"},
		{"a source in a nested type only", "public class F\n{\n    class G { static object[] Cases = { new object[] { \"a\" } }; }\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 3: a test case source in a file that declares another type"},
		{"a source beside a nested helper", sourceFile(cases2("private static class Setup { internal static void Add() { } }"), "string a"), "line 6: a test case source in a file that declares another type"},
		{"a source beside an enum", sourceFile("enum E { A }\n    "+cases, "string a"), "line 5: a test case source in a file that declares another type"},
		{"a source beside a delegate type", sourceFile("delegate void D();\n    "+cases, "string a"), "line 5: a test case source in a file that declares another type"},
		{"a source in a file with a using static directive", "using static System.Math;\n" + sourceFile(cases, "string a"), "line 1: a test case source in a file with a using static directive"},
		{"a source in a file with a global using static directive", "global using static System.Math;\n" + sourceFile(cases, "string a"), "line 1: a test case source in a file with a using static directive"},
		{"a source whose type carries an attribute the reader does not model", strings.Replace(sourceFile(cases, "string a"), "[TestFixture]", "[TestFixture, TestFixtureSource(\"Args\")]", 1), "line 2: " + unmodeled},
		{"a source beside an indexer", sourceFile(cases2(`public string this[int i] => "";`), "string a"), "line 6: a test case source beside an indexer"},
		{"a source beside a type with no body", sourceFile(cases, "string a") + "public class TestCaseSourceAttribute(string name) : System.Attribute;\n", "line 9: a test case source in a file that declares another type"},
		{"a static test method", sourceFile(cases2("[TestCase(\"b\")]\n    public static void n(string b) { }"), "string a"), "line 7: " + otherStatic},
		{"a source method that returns a value", strings.Replace(sourceFile(cases, "string a"), "public void m(", "public int m(", 1), "line 7: test cases on a method that is not a plain void method"},
		{"an async void source method", strings.Replace(sourceFile(cases, "string a"), "public void m(", "public async void m(", 1), "line 7: test cases on a method that is not a plain void method"},
		{"a source method that returns a task by reference", strings.Replace(sourceFile(cases, "string a"), "public void m(", "public ref Task m(", 1), "line 7: test cases on a method that is not a plain void method"},
		{"a parameter attribute", sourceFile(cases, "[NotNull] string a"), "line 7: " + unmodeled},
		{"a verbatim modeled name without its suffix", sourceFile(cases2("[@Category(\"x\")]\n    public void n() { }"), "string a"), "line 6: " + unmodeled},
		{"an attribute outside NUnit of a modeled name", sourceFile(cases2("[Vendor.Category(\"x\")]\n    public void n() { }"), "string a"), "line 6: " + unmodeled},
		{"a method group argument", sourceFile(`static object[] Cases = { new object[] { object.ReferenceEquals } };`, "object a"), "line 5: " + argument},
		{"the Type.Missing sentinel", sourceFile(`static object[] Cases = { new object[] { "a", Type.Missing } };`, "string a, Type b = null"), "line 5: " + argument},
		{"a static constructor", sourceFile(cases2("static F() { }"), "string a"), "line 6: " + otherStatic},
		{"a static method", sourceFile(cases2("static void Helper() { }"), "string a"), "line 6: " + otherStatic},
		{"a static field with no initializer", sourceFile(cases2("static int counter;"), "string a"), "line 6: " + otherStatic},
		{"a static auto-property with an initializer", sourceFile(cases2("static int P { get; } = 1;"), "string a"), "line 6: " + otherStatic},
		{"a static event with an initializer", sourceFile(cases2("static event System.Action E = () => { };"), "string a"), "line 6: " + otherStatic},
		{"a constant", sourceFile(cases2("const int Max = 3;"), "string a"), "line 6: " + otherStatic},
		{"a module initializer", sourceFile(cases2("[System.Runtime.CompilerServices.ModuleInitializer]\n    internal static void Init() { }"), "string a"), "line 6: " + unmodeled},
		{"a static object[] field no source names", sourceFile(cases2(`static object[] Unused = { new object[] { "b" } };`), "string a"), "line 6: " + otherStatic},
		{"an attribute on the source field", sourceFile("[ThreadStatic]\n    "+cases, "string a"), "line 5: " + unmodeled},
		{"an attribute on the assembly", "[assembly: LevelOfParallelism(2)]\n" + sourceFile(cases, "string a"), "line 1: " + unmodeled},
		{"a static constructor that calls another file (audit)", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture() { Outer.Prepare(); }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + otherStatic},
		{"reflection in a static constructor (audit)", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture()\n    {\n        ((object[])typeof(Fixture).GetField(\"Cases\").GetValue(null))[0] = new object[] { \"new\" };\n    }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + otherStatic},
		{"a scalar element", sourceFile(`static object[] Cases = { "a" };`, "string a"), "line 5: " + element},
		{"a null element", sourceFile(`static object[] Cases = { null };`, "string a"), "line 5: " + element},
		{"another array as an element", sourceFile(`static object[] Cases = { new[] { "a" } };`, "string a"), "line 5: " + element},
		{"case data as an element", sourceFile(`static object[] Cases = { new TestCaseData("a") };`, "string a"), "line 5: " + element},
		{"cast case data as an element", sourceFile(`static object[] Cases = { (object)new TestCaseData("a") };`, "string a"), "line 5: " + element},
		{"wrapped case data as an element", sourceFile(`static object[] Cases = { (new TestCaseData("a")) };`, "string a"), "line 5: " + element},
		{"a call as an element (audit)", sourceFile(`static object[] Cases = { Rows.Make() };`, "string a, string b"), "line 5: " + element},
		{"a null argument", sourceFile(`static object[] Cases = { new object[] { null } };`, "string a"), "line 5: " + argument},
		{"a call argument", sourceFile(`static object[] Cases = { new object[] { Rows.Make() } };`, "Quality a"), "line 5: " + argument},
		{"a number argument", sourceFile(`static object[] Cases = { new object[] { 1 } };`, "int a"), "line 5: " + argument},
		{"a string for another parameter type", sourceFile(`static object[] Cases = { new object[] { "1" } };`, "int a"), "line 5: " + argument},
		{"a member of another type", sourceFile(`static object[] Cases = { new object[] { Resolution.R480p } };`, "Quality a"), "line 5: " + argument},
		{"a qualified member", sourceFile(`static object[] Cases = { new object[] { Qualities.Quality.SDTV } };`, "Quality a"), "line 5: " + argument},
		{"a concatenated argument", sourceFile(`static object[] Cases = { new object[] { "a" + "b" } };`, "string a"), "line 5: " + argument},
		{"a nested new argument", sourceFile(`static object[] Cases = { new object[] { new int[] { 1 } } };`, "int a"), "line 5: " + argument},
		{"an argument for an object parameter", sourceFile(cases, "object a"), "line 5: " + argument},
		{"too few arguments", sourceFile(cases, "string a, Quality b"), "line 5: a test case source row whose arguments do not match its method's parameters"},
		{"too many arguments", sourceFile(`static object[] Cases = { new object[] { "a", Quality.SDTV } };`, "string a"), "line 5: a test case source row whose arguments do not match its method's parameters"},
		{"a method with no parameters", sourceFile(cases, ""), "line 7: a test case source method with no parameters"},
		{"a params parameter", sourceFile(cases, "params string[] a"), "line 7: " + param},
		{"a ref parameter", sourceFile(cases, "ref string a"), "line 7: " + param},
		{"a nullable parameter", sourceFile(cases, "string? a"), "line 7: " + param},
		{"a qualified parameter type", sourceFile(cases, "System.String a"), "line 7: " + param},
		{"a generic parameter type", sourceFile(cases, "List<string> a"), "line 7: " + param},
		{"a source an instance method writes", sourceFile(cases2(`public void Reset() { Cases[0] = "new"; }`), "string a"), "line 7: " + mention},
		{"a source a constructor initializer assigns", sourceFile(cases2(`public F() : this(Cases = new object[] { "old", "new" }) { }`+"\n    private F(object[] rows) { }"), "string a"), "line 8: " + mention},
		{"a source an interpolation hole assigns", sourceFile(cases2(`string S = $"{Cases = new object[] { "old", "new" }}";`), "string a"), "line 7: " + mention},
		{"a source read in code", sourceFile(cases2(`int Count => Cases.Length;`), "string a"), "line 7: " + mention},
		{"a parameter named like the source", sourceFile(cases, "string Cases"), "line 6: " + mention},
		{"a source named in a string", sourceFile(cases2(`public object Field() => typeof(F).GetField("Cases");`), "string a"), "line 7: " + mention},
		{"a source beside an interpolated string", sourceFile(cases2(`public string Name() => $"{"\u0043ases"}";`), "string a"), "line 7: " + mention},
		{"a source beside an interpolated string with no hole", sourceFile(cases2(`public string Name() => $"unrelated";`), "string a"), "line 7: " + mention},
		{"a source named in another attribute", sourceFile(cases2("[Description(nameof(Cases))]\n    public void n() { }"), "string a"), "line 8: " + mention},
		{"a Unicode escape in a hole", sourceFile(cases2(`string S = $"{C\u0061ses[0]}";`), "string a"), "line 6: a Unicode escape in an identifier is not read"},
		{"a formatting character in a hole (audit)", sourceFile(cases2("string S = $\"{Ca\u200dses[0] = \"new\"}\";"), "string a"), "line 6: a formatting character in code is not read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := extractFixture([]byte(c.src))
			if err == nil || err.Error() != c.want {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// TestExtractFixtureReadsPastOperators: block bodied operators end at their
// blocks, so no test method after them, or its rows, is dropped from a read
// that succeeds.
func TestExtractFixtureReadsPastOperators(t *testing.T) {
	for name, operators := range map[string]string{
		"== and !=":           "public static bool operator ==(F a, F b) { return true; }\n    public static bool operator !=(F a, F b) { return false; }",
		">= and <=":           "public static bool operator >=(F a, F b) { return true; }\n    public static bool operator <=(F a, F b) { return false; }",
		"a compound operator": "public void operator +=(F b) { }",
	} {
		t.Run(name, func(t *testing.T) {
			src := "using NUnit.Framework;\npublic class F\n{\n    " + operators + `
    [TestCase("a")]
    public void first(string a) { Assert.That(a, Is.Not.Null); }
    private static int counter;
    [TestCase("b")]
    public void second(string b) { Assert.That(b, Is.Not.Null); }
}`
			methods, err := extractFixture([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(methods) != 2 || methods[0].Name != "first" || methods[1].Name != "second" {
				t.Fatalf("methods = %+v, want first and second", methods)
			}
			if got := [][]string{rows(t, methods[0]), rows(t, methods[1])}; !slices.Equal(got[0], []string{`["a"]`}) || !slices.Equal(got[1], []string{`["b"]`}) {
				t.Errorf("rows %q, want [a] and [b]", got)
			}
		})
	}
}
