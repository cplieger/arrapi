package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

func TestExtractFixture(t *testing.T) {
	const src = `using FluentAssertions;
using NUnit.Framework;
using NzbDrone.Core.Parser;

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
        Parser.ParseReleaseGroup("x").Should().BeNull();
    }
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
	want := []string{
		`["Movie (2020) [Group]","Group"]`,
		`["C:\\Movies\\Movie \"Cut\".mkv",null]`,
		`["Movie ë","ë"]`,
		`[")",","]`,
	}
	if got := rows(t, m); !slices.Equal(got, want) {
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

// TestExtractFixtureMembers: NUnit's test case attribute spellings and the
// donors' argument forms are read.
func TestExtractFixtureMembers(t *testing.T) {
	const src = `using NUnit.Framework; using FluentAssertions;
using NzbDrone.Core.Parser;
using NzbDrone.Core.Test.Framework;

namespace Arr.Test;

[TestFixture()]
public class F : CoreTest
{
    [TestCase("a", 1, true)]
    [TestCaseAttribute("b", 0, false)]
    [NUnit.Framework.TestCase("c", 2147483647, true)]
    [global::NUnit.Framework.TestCaseAttribute(null, 3, false)]
    [TestCase("e", 5, true), Test]
    [@TestCaseAttribute("f", 6, false)]
    public void first(string title, int version, bool proper)
    {
        Parser.ParseQuality(title).Revision.Version.Should().Be(version);
    }

    private void second()
    {
        Parser.ParseQuality("x");
    }

    [TestCase("g")]
    public void third(string title) => Parser.ParseQuality(title);

    [SetUp]
    public void Setup()
    {
        // nothing to set up
    }
}
`
	_, err := extractFixture([]byte(src))
	if err == nil || err.Error() != "line 27: a fixture member that is not a void method or a static object[] field" {
		t.Errorf("an expression-bodied test method: %v", err)
	}
	methods, err := extractFixture([]byte(strings.Replace(src, "=> Parser.ParseQuality(title);", "{ Parser.ParseQuality(title); }", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 || methods[0].Name != "first" || methods[1].Name != "third" {
		t.Fatalf("methods = %+v, want first and third", methods)
	}
	want := []string{
		`["a",{"code":"1"},{"code":"true"}]`,
		`["b",{"code":"0"},{"code":"false"}]`,
		`["c",{"code":"2147483647"},{"code":"true"}]`,
		`[null,{"code":"3"},{"code":"false"}]`,
		`["e",{"code":"5"},{"code":"true"}]`,
		`["f",{"code":"6"},{"code":"false"}]`,
	}
	if got := rows(t, methods[0]); !slices.Equal(got, want) {
		t.Errorf("first's cases = %q, want %q", got, want)
	}
	if got := rows(t, methods[1]); !slices.Equal(got, []string{`["g"]`}) {
		t.Errorf("third's cases = %q", got)
	}
	if want := []string{"Parser.ParseQuality", "title", ".Revision.Version.Should", ".Be", "version"}; !slices.Equal(methods[0].Body, want) {
		t.Errorf("first's body = %q, want %q", methods[0].Body, want)
	}
}

// TestExtractFixtureSources: the source forms the donors use are read.
func TestExtractFixtureSources(t *testing.T) {
	const src = `using NUnit.Framework;
using NzbDrone.Core.Qualities;

[TestFixture]
public class F
{
    public static object[] Pairs =
    {
        new object[] { "SD TV", Quality.SDTV },
        new object[] { "480p WEB-DL",  Quality.WEBDL480p },
    };

    private static readonly object[] Singles = { new object[] { Quality.SDTV }, new object[] { Quality.DVD, }, };

    public static object[] Defaults = { new object[] { "x", Quality.SDTV, Modifier.NONE } };

    public static object[] Names = new object[] { new object[] { "a", "b" } };

    public static object[] Untyped = new[] { new object[] { "c", "d" } };

    [SetUp]
    public void Setup() { }

    [Test]
    [TestCaseSource(nameof(Pairs))]
    public void pairs(string title, Quality quality)
    {
        Parse(title);
    }

    [TestCaseSource("Pairs")]
    public void pairs_again(string title, Quality quality) { Parse(title); }

    [TestCaseSource("Singles")]
    public void singles(Quality quality) { Parse(quality); }

    [TestCaseSource(nameof(Defaults))]
    public void defaults(string title, Quality quality, Modifier modifier = Modifier.REMUX) { Parse(title); }

    [global::NUnit.Framework.TestCase("x", "y")]
    [TestCaseSource(nameof(Names))]
    [TestCaseSource(nameof(Untyped))]
    public void names(string title, string expected = "none") { Parse(title); }

    [TestCase]
    public void no_arguments() { Parse(null); }

    private void Parse(object value) { }
}
`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	pairs := []string{`["SD TV",{"code":"Quality.SDTV"}]`, `["480p WEB-DL",{"code":"Quality.WEBDL480p"}]`}
	want := map[string][]string{
		"pairs":        pairs,
		"pairs_again":  pairs,
		"singles":      {`[{"code":"Quality.SDTV"}]`, `[{"code":"Quality.DVD"}]`},
		"defaults":     {`["x",{"code":"Quality.SDTV"},{"code":"Modifier.NONE"}]`},
		"names":        {`["x","y"]`, `["a","b"]`, `["c","d"]`},
		"no_arguments": {`[]`},
	}
	var names []string
	for _, m := range methods {
		names = append(names, m.Name)
	}
	if !slices.Equal(names, []string{"pairs", "pairs_again", "singles", "defaults", "names", "no_arguments"}) {
		t.Fatalf("methods %q, want pairs, pairs_again, singles, defaults, names and no_arguments", names)
	}
	for _, m := range methods {
		if got := rows(t, m); !slices.Equal(got, want[m.Name]) {
			t.Errorf("%s's cases = %q, want %q", m.Name, got, want[m.Name])
		}
	}
}

type refusalCase struct{ name, src, want string }

func checkRefusals(t *testing.T, cases []refusalCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := extractFixture([]byte(c.src))
			if err == nil || err.Error() != c.want {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// testMember is the one member of the class methodFile writes; an empty
// body is { }.
type testMember struct{ attrs, head, body string }

func methodFile(m testMember) string {
	if m.body == "" {
		m.body = "{ }"
	}
	return "using NUnit.Framework;\npublic class F\n{\n    " + m.attrs + "\n    " + m.head + " " + m.body + "\n}\n"
}

// TestWrites: each write form and each comparison form, = and == first.
func TestWrites(t *testing.T) {
	for code, want := range map[string]bool{
		"a = b": true, "a += b": true, "a ??= b": true, "a <<= b": true, "a >>= b": true, "a++": true, "a--": true,
		"a == b": false, "a != b": false, "a <= b": false, "a >= b": false, "a => b": false, "a < b": false, "a + b": false, "= b": true, "== b": false,
		`Check("+" == value)`: false, "Check(x is List<List<int>> == flag)": false,
	} {
		s, err := cslex.Lex([]byte(code))
		if err != nil {
			t.Fatal(err)
		}
		toks, err := s.Code()
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for i := range toks {
			w := writes(toks, i)
			got = got || w
		}
		if got != want {
			t.Errorf("%q: writes %t, want %t", code, got, want)
		}
	}
}

// TestExtractFixtureReadsComparisons: a comparison, a conditional, a lambda
// or global:: inside an argument list is no assignment or named argument.
func TestExtractFixtureReadsComparisons(t *testing.T) {
	src := methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(string a)", body: `{ Check(a == "b", a != "c", 1 <= 2, 2 >= 1, a.Length > 0 ? a : "c", s => s, global::System.String.Empty); }` + "\n    private void Check(bool v, bool w, bool x, bool y, string z, System.Func<string, string> f, string e) { }"})
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Check", "a", "a", "a.Length", "a", "s", "s", "global", "System.String.Empty"}; len(methods) != 1 || !slices.Equal(methods[0].Body, want) {
		t.Errorf("methods = %+v, want m with body %q", methods, want)
	}
}

// TestExtractFixtureRefuses: member refusals, each with its line.
func TestExtractFixtureRefuses(t *testing.T) {
	const void = "public void m(string a)"
	const shape = "a fixture member that is not a void method or a static object[] field"
	const form = "a test case argument in a form its parameter's type does not admit"
	const arity = "a test case row whose arguments do not match its method's parameters"
	const names = "an attribute that names TestCase in a form that is not read"
	const producer = "an attribute that makes test cases the reader cannot see"
	const other = "an attribute on a test case method is not read"
	const setup = "a setup method that is not public, parameterless and empty"
	const assign = "an assignment inside an argument list is not read"
	checkRefusals(t, []refusalCase{
		{"rows with no method", "public class F\n{\n    [TestCase(\"a\")]\n}\n", "line 4: attributes with no member after them"},
		{"rows at the end of the file", `[TestCase("a")]`, "line 1: attributes with no member after them"},
		{"rows before a lone semicolon (malformed)", "public class F\n{\n    [TestCase(\"a\")]\n    ;\n}\n", "line 4: " + shape},
		{"unterminated attribute (malformed)", `[TestCase("a"`, "line 1: an unterminated attribute list"},
		{"unterminated body (malformed)", `public class F { [TestCase("a")] public void m() { x`, "line 1: an unterminated block"},
		{"conditional compilation", "#if DEBUG\nstatic void Log() { }\n#endif\n" + methodFile(testMember{attrs: `[TestCase("a")]`, head: void}), "line 1: conditional compilation is not read"},
		{"a } that closes nothing (malformed)", "}", "line 1: a } that closes no block"},
		{"a top-level statement", "using NUnit.Framework;\nSystem.Console.WriteLine(\"setup\");\npublic class F\n{\n    [TestCase(\"a\")]\n    public void m(string a) { }\n}\n", "line 2: a statement or member outside a type"},
		{"a test method outside every type", "using NUnit.Framework;\n[TestCase(\"a\")]\nvoid m(string a) { }\n", "line 3: a statement or member outside a type"},
		{"an alias", "using TC = NUnit.Framework.TestCaseAttribute;\n" + methodFile(testMember{attrs: `[TestCase("a")]`, head: void}), "line 1: a using alias in a fixture file is not read"},
		{"a verbatim TestCase", methodFile(testMember{attrs: `[@TestCase("a")]`, head: void}), "line 4: " + names},
		{"a verbatim TestCaseSource", methodFile(testMember{attrs: `[@TestCaseSource("Cases")]`, head: void}), "line 4: " + names},
		{"a qualification NUnit does not use", methodFile(testMember{attrs: `[Framework.TestCase("a")]`, head: void}), "line 4: " + names},
		{"a global TestCaseSource outside NUnit", methodFile(testMember{attrs: `[global::TestCaseSource("Cases")]`, head: void}), "line 4: " + names},
		{"an attribute target", methodFile(testMember{attrs: `[method: TestCase("a")]`, head: void}), "line 4: an attribute target is not read"},
		{"an assembly attribute", "using NUnit.Framework;\n[assembly: Explicit]\npublic class F\n{\n    [TestCase(\"a\")]\n    public void m(string a) { }\n}\n", "line 2: an attribute target is not read"},
		{"Theory", methodFile(testMember{attrs: `[Theory]`, head: void}), "line 4: " + producer},
		{"Combinatorial with a test case", methodFile(testMember{attrs: `[TestCase("a")] [Combinatorial]`, head: void}), "line 4: " + producer},
		{"a Values parameter", methodFile(testMember{attrs: `[Test]`, head: `public void m([Values("a", "b")] string a)`}), "line 5: " + producer},
		{"a Values parameter beside a test case", methodFile(testMember{attrs: `[TestCase("a")]`, head: `public void m(string a, [ValuesAttribute(1, 2)] int b)`}), "line 5: " + producer},
		{"a Random parameter on a helper", methodFile(testMember{attrs: ``, head: `private void m([Random(1, 9, 3)] int a)`}), "line 5: " + producer},
		{"a Values parameter after another list", methodFile(testMember{attrs: `[Test]`, head: `public void m([System.Diagnostics.CodeAnalysis.NotNull][Values(1, 2)] int a)`}), "line 5: " + producer},
		{"a Values parameter of a method named async", methodFile(testMember{attrs: `[Test]`, head: `public void async([Values(1, 2)] int a)`}), "line 5: " + producer},
		{"a Values parameter after a tuple return", methodFile(testMember{attrs: `[Test]`, head: `public (int, int) m([Values(1, 2)] int a)`, body: "{ return (a, a); }"}), "line 5: " + producer},
		{"a setup attribute on a parameter", methodFile(testMember{attrs: `[TestCase("a")]`, head: `public void m([SetUp] string a)`}), "line 5: a test case or setup attribute on a member that is not a method"},
		{"a test case on a parameter", methodFile(testMember{attrs: ``, head: `public void m([TestCase("a")] string a)`}), "line 5: a test case attribute on a parameter is not read"},
		{"another attribute on a test case method", methodFile(testMember{attrs: `[TestCase("a")] [SetCulture("en-US")]`, head: void}), "line 4: " + other},
		{"Ignore on a test case method", methodFile(testMember{attrs: `[TestCase("a")] [Ignore("flaky")]`, head: void}), "line 4: " + other},
		{"a setup attribute on a test case method", methodFile(testMember{attrs: `[TestCase] [SetUp]`, head: "public void m()"}), "line 4: " + other},
		{"a Test with arguments", methodFile(testMember{attrs: `[TestCase("a")] [Test(Description = "x")]`, head: void}), "line 4: a fixture, test or setup attribute with arguments is not read"},
		{"a source named by its type and name", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { new object[] { \"a\" } };\n    [TestCaseSource(typeof(F), nameof(Cases))]\n    " + void + " { }\n}\n", "line 5: a test case source named other than by nameof(Name) or a string"},
		{"a source named by a qualified nameof", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { new object[] { \"a\" } };\n    [TestCaseSource(nameof(F.Cases))]\n    " + void + " { }\n}\n", "line 5: a test case source named other than by nameof(Name) or a string"},
		{"a concatenated argument", methodFile(testMember{attrs: `[TestCase("a" + "b")]`, head: void}), "line 4: " + form},
		{"a named property", methodFile(testMember{attrs: `[TestCase("a", Description = "b")]`, head: void}), "line 4: " + form},
		{"a named Ignore", methodFile(testMember{attrs: `[TestCase("a", Ignore = "reason")]`, head: void}), "line 4: " + form},
		{"an interpolated argument", methodFile(testMember{attrs: `[TestCase($"a")]`, head: void}), "line 4: a fixture file with an interpolated string"},
		{"a typeof argument", methodFile(testMember{attrs: `[TestCase(typeof(string))]`, head: void}), "line 4: " + form},
		{"an empty argument (malformed)", methodFile(testMember{attrs: `[TestCase("a",)]`, head: "public void m(string a, string b)"}), "line 4: " + form},
		{"a char argument", methodFile(testMember{attrs: `[TestCase('x')]`, head: void}), "line 4: " + form},
		{"an array argument", methodFile(testMember{attrs: `[TestCase(new[] { "a" })]`, head: void}), "line 4: " + form},
		{"a number for a string", methodFile(testMember{attrs: `[TestCase(1)]`, head: void}), "line 4: " + form},
		{"a string for an int", methodFile(testMember{attrs: `[TestCase("1")]`, head: "public void m(int a)"}), "line 4: " + form},
		{"true for an int", methodFile(testMember{attrs: `[TestCase(true)]`, head: "public void m(int a)"}), "line 4: " + form},
		{"a negative number", methodFile(testMember{attrs: `[TestCase(-1)]`, head: "public void m(int a)"}), "line 4: " + form},
		{"a hexadecimal number", methodFile(testMember{attrs: `[TestCase(0x1)]`, head: "public void m(int a)"}), "line 4: " + form},
		{"a number with a separator", methodFile(testMember{attrs: `[TestCase(1_000)]`, head: "public void m(int a)"}), "line 4: " + form},
		{"a number past int", methodFile(testMember{attrs: `[TestCase(2147483648)]`, head: "public void m(int a)"}), "line 4: " + form},
		{"null for a bool", methodFile(testMember{attrs: `[TestCase(null)]`, head: "public void m(bool a)"}), "line 4: " + form},
		{"a comparison", methodFile(testMember{attrs: `[TestCase(1 == 1)]`, head: "public void m(bool a)"}), "line 4: " + form},
		{"an argument for another parameter type", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(Language a)"}), "line 4: " + form},
		{"an argument on its own line", methodFile(testMember{attrs: "[TestCase(\n        'x')]", head: void}), "line 5: " + form},
		{"an inline row short by one", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(string a, string b)"}), "line 4: " + arity},
		{"an inline row long by one", methodFile(testMember{attrs: `[TestCase("a", "b")]`, head: void}), "line 4: " + arity},
		{"an inline row that leans on a default", methodFile(testMember{attrs: `[TestCase("Movie")]`, head: `public void m(string title, string expected = "Group")`}), "line 4: " + arity},
		{"a params parameter", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(params string[] a)"}), "line 5: a test case method parameter that is not read"},
		{"a parameter on its own line", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(\n        ref string a)"}), "line 6: a test case method parameter that is not read"},
		{"a parameter on the line after its attribute", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m([System.Diagnostics.CodeAnalysis.NotNull]\n        ref string a)"}), "line 6: a test case method parameter that is not read"},
		{"a private test case method", methodFile(testMember{attrs: `[TestCase("a")]`, head: "private void m(string a)"}), "line 5: test cases on a method that is not public"},
		{"a test case on a property", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public int P", body: "{ get; set; }"}), "line 5: " + shape},
		{"a test case method that returns a value", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public int m(string a)", body: "{ return 0; }"}), "line 5: " + shape},
		{"a tuple return", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public (int, int) m(string a)", body: "{ return (1, 2); }"}), "line 5: " + shape},
		{"an async void test case method", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public async void m(string a)", body: "{ await System.Threading.Tasks.Task.Yield(); }"}), "line 5: " + shape},
		{"a test case method that returns a Task", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public System.Threading.Tasks.Task m(string a)", body: "{ return System.Threading.Tasks.Task.CompletedTask; }"}), "line 5: " + shape},
		{"a test case method that returns a Task of a value", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public System.Threading.Tasks.Task<int> m(string a)", body: "{ return System.Threading.Tasks.Task.FromResult(1); }"}), "line 5: " + shape},
		{"a static test case method", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public static void m(string a)"}), "line 5: " + shape},
		{"a generic method", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m<T>(string a)"}), "line 5: " + shape},
		{"a head that runs past its parameter list (malformed)", methodFile(testMember{attrs: `[TestCase("a")]`, head: "public void m(string a) where T : class"}), "line 5: " + shape},
		{"a constructor", methodFile(testMember{attrs: ``, head: "public F()"}), "line 5: " + shape},
		{"an override", "using NUnit.Framework;\npublic class F : System.IO.StringWriter\n{\n    public override void Flush() { }\n}\n", "line 4: " + shape},
		{"an explicit interface implementation", "using NUnit.Framework;\npublic class F : System.IDisposable\n{\n    void System.IDisposable.Dispose() { }\n}\n", "line 4: " + shape},
		{"a static helper", methodFile(testMember{attrs: ``, head: "private static void Helper()"}), "line 5: " + shape},
		{"an operator", "using NUnit.Framework;\npublic class F\n{\n    public static bool operator ==(F a, F b) => true;\n    public static bool operator !=(F a, F b) => false;\n}\n", "line 4: " + shape},
		{"a field", "using NUnit.Framework;\npublic class F\n{\n    private int count;\n}\n", "line 4: " + shape},
		{"a property", "using NUnit.Framework;\npublic class F\n{\n    public int P { get; set; }\n}\n", "line 4: " + shape},
		{"an indexer", "using NUnit.Framework;\npublic class F\n{\n    public string this[int i] => \"\";\n}\n", "line 4: " + shape},
		{"a constant", "using NUnit.Framework;\npublic class F\n{\n    const int Max = 3;\n}\n", "line 4: " + shape},
		{"an assignment inside the parser call", methodFile(testMember{attrs: `[TestCase("a")]`, head: void, body: "{ string t; Parse(t = a); }\n    private void Parse(string s) { }"}), "line 5: " + assign},
		{"a compound assignment inside a call", methodFile(testMember{attrs: `[TestCase("a")]`, head: void, body: "{ string t = a; Parse(t += a); }\n    private void Parse(string s) { }"}), "line 5: " + assign},
		{"an increment inside a call", methodFile(testMember{attrs: `[TestCase("a")]`, head: void, body: "{ int n = 0; Count(n++); }\n    private void Count(int c) { }"}), "line 5: " + assign},
		{"a shift assignment inside a call", methodFile(testMember{attrs: `[TestCase("a")]`, head: void, body: "{ int n = 1; Count(n <<= 1); }\n    private void Count(int c) { }"}), "line 5: " + assign},
		{"a named argument", methodFile(testMember{attrs: `[TestCase("a")]`, head: void, body: "{ Parse(s: a); }\n    private void Parse(string s) { }"}), "line 5: a named argument is not read"},
		{"a setup with a body", methodFile(testMember{attrs: `[SetUp]`, head: "public void S()", body: "{ System.Console.WriteLine(); }"}), "line 4: " + setup},
		{"a teardown with a body", methodFile(testMember{attrs: `[TearDown]`, head: "public void T()", body: "{ System.Console.WriteLine(); }"}), "line 4: " + setup},
		{"a one-time setup with parameters", methodFile(testMember{attrs: `[OneTimeSetUp]`, head: "public void S(int a)"}), "line 4: " + setup},
		{"a one-time teardown with parameters", methodFile(testMember{attrs: `[OneTimeTearDown]`, head: "public void T(int a)"}), "line 4: " + setup},
		{"a private setup", methodFile(testMember{attrs: `[SetUp]`, head: "private void S()"}), "line 4: " + setup},
	})
}

// inlineFile is a fixture file whose class holds members before one
// test case method.
func inlineFile(members string) string {
	return "using NUnit.Framework;\n[TestFixture]\npublic class F\n{\n    " + members + "\n    [TestCase(\"a\")]\n    public void m(string a) { }\n}\n"
}

// TestExtractFixtureRefusesFiles: file refusals, each with its line.
func TestExtractFixtureRefusesFiles(t *testing.T) {
	const another = "a fixture file that declares another type"
	const unmodeled = "a fixture file with an attribute the reader does not model"
	const plain = "a fixture type that is not a plain class"
	const named = "a fixture class named like an attribute"
	const bracket = "a [ that opens neither an attribute list nor []"
	src := inlineFile("")
	checkRefusals(t, []refusalCase{
		{"a second type", src + "public class G { }\n", "line 9: " + another},
		{"a nested type", inlineFile("public class G { private int count; }"), "line 5: " + another},
		{"an enum beside the class", inlineFile("enum E { A }"), "line 5: " + another},
		{"a delegate beside the class", inlineFile("delegate void D();"), "line 5: " + another},
		{"a using static directive", "using static System.Math;\n" + src, "line 1: a fixture file with a using static directive"},
		{"a global using static directive", "global using static System.Math;\n" + src, "line 1: a fixture file with a using static directive"},
		{"a using inside a namespace", "namespace N\n{\n    using NUnit.Framework;\n    public class F { [TestCase(\"a\")] public void m(string a) { } }\n}\n", "line 3: a using directive inside a namespace is not read"},
		{"a using after a file-scoped namespace", "namespace N;\nusing NUnit.Framework;\npublic class F { [TestCase(\"a\")] public void m(string a) { } }\n", "line 2: a using directive inside a namespace is not read"},
		{"Ignore on the class", strings.Replace(src, "[TestFixture]", "[Ignore(\"broken\")]", 1), "line 2: " + unmodeled},
		{"Explicit on the class", strings.Replace(src, "[TestFixture]", "[TestFixture, Explicit]", 1), "line 2: " + unmodeled},
		{"Platform on a helper", inlineFile("[Platform(\"Win\")]\n    private void Helper() { }"), "line 5: " + unmodeled},
		{"Category on the class", strings.Replace(src, "[TestFixture]", "[Category(\"parser\")]", 1), "line 2: " + unmodeled},
		{"a fixture source", strings.Replace(src, "[TestFixture]", "[TestFixtureSource(\"Args\")]", 1), "line 2: " + unmodeled},
		{"a parameter attribute", inlineFile("private void Helper([System.Diagnostics.CodeAnalysis.NotNull] string a) { }"), "line 5: " + unmodeled},
		{"a verbatim modeled name without its suffix", inlineFile("[@Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"a modeled name outside NUnit", inlineFile("[Vendor.Testing.Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"a modeled name under part of NUnit's path", inlineFile("[Framework.Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"a test case attribute on the class", strings.Replace(src, "[TestFixture]", "[TestFixture, TestCase(\"b\")]", 1), "line 2: a test case or setup attribute on a member that is not a method"},
		{"a TestFixture with arguments", strings.Replace(src, "[TestFixture]", "[TestFixture(1)]", 1), "line 2: a fixture, test or setup attribute with arguments is not read"},
		{"a TestFixture with a named Ignore", strings.Replace(src, "[TestFixture]", "[TestFixture(Ignore = \"x\")]", 1), "line 2: a fixture, test or setup attribute with arguments is not read"},
		{"no using NUnit.Framework directive", "[NUnit.Framework.TestFixture]\npublic class F\n{\n    [NUnit.Framework.TestCase(\"a\")]\n    public void m(string a) { }\n}\n", "line 2: a fixture file with no using NUnit.Framework directive"},
		{"a partial class", strings.Replace(src, "public class F", "public partial class F", 1), "line 3: " + plain},
		{"a partial modifier on its own line", strings.Replace(src, "public class F", "public\npartial class F", 1), "line 4: " + plain},
		{"an abstract class", strings.Replace(src, "public class F", "public abstract class F", 1), "line 3: " + plain},
		{"a generic class", strings.Replace(src, "public class F", "public class F<T>", 1), "line 3: " + plain},
		{"a class with a primary constructor", strings.Replace(src, "public class F", "public class F(int seed)", 1), "line 3: " + plain},
		{"a struct", strings.Replace(src, "public class F", "public struct F", 1), "line 3: " + plain},
		{"a record", strings.Replace(src, "public class F", "public record F", 1), "line 3: " + plain},
		{"a class named like a test case attribute", strings.Replace(src, "public class F", "public class TestCaseAttribute : System.Attribute", 1), "line 3: " + named},
		{"a class named like a fixture attribute without its suffix", strings.Replace(src, "public class F", "public class TestFixture", 1), "line 3: " + named},
		{"a class with a doubled suffix", strings.Replace(src, "public class F", "public class TestCaseAttributeAttribute : System.Attribute", 1), "line 3: " + named},
		{"an interpolated string", inlineFile("private void Log() { System.Console.WriteLine($\"x\"); }"), "line 5: a fixture file with an interpolated string"},
		{"an index in a body", inlineFile("private void Log() { System.Console.WriteLine(System.Environment.GetCommandLineArgs()[0]); }"), "line 5: " + bracket},
		{"an attribute on a local function", inlineFile("private void Log() { [SetUp] void Local() { } Local(); }"), "line 5: " + bracket},
		{"a static object[] field no source names", inlineFile("static object[] Unused = { new object[] { \"b\" } };"), "line 5: a static object[] field no test case source names"},
	})
}

// sourceFile is a fixture file whose class holds members before a method
// with params that a TestCaseSource of Cases marks.
func sourceFile(members, params string) string {
	return "using NUnit.Framework;\n[TestFixture]\npublic class F\n{\n    " + members + "\n    [TestCaseSource(nameof(Cases))]\n    public void m(" + params + ") { }\n}\n"
}

// TestExtractFixtureRefusesSources: source refusals, each with its line.
func TestExtractFixtureRefusesSources(t *testing.T) {
	const cases = `static object[] Cases = { new object[] { "a" } };`
	cases2 := func(more string) string { return cases + "\n    " + more }
	const shape = "a fixture member that is not a void method or a static object[] field"
	const mention = "a test case source named outside its declaration"
	const element = "a test case source element that is not new object[] { ... }"
	const form = "a test case argument in a form its parameter's type does not admit"
	const param = "a test case method parameter that is not read"
	checkRefusals(t, []refusalCase{
		{"a source the file does not declare", sourceFile(`private void Parse() { }`, "string a"), "line 6: a test case source that is not one static object[] field of its type"},
		{"an instance source field", sourceFile(`public object[] Cases = { new object[] { "a" } };`, "string a"), "line 5: " + shape},
		{"a source field of another array type", sourceFile(`static string[] Cases = { "a" };`, "string a"), "line 5: " + shape},
		{"a source field of a collection expression", sourceFile(`static object[] Cases = [new object[] { "a" }];`, "string a"), "line 5: " + shape},
		{"a source with an initializer suffix", sourceFile(`static object[] Cases = new object[] { new object[] { "a" } } as object[];`, "string a"), "line 5: a test case source whose initializer is not one array"},
		{"an initializer suffix on its own line", sourceFile("static object[] Cases = new object[] { new object[] { \"a\" } }\n        as object[];", "string a"), "line 6: a test case source whose initializer is not one array"},
		{"an empty source element (malformed)", sourceFile(`static object[] Cases = { , };`, "string a"), "line 6: an empty test case source element"},
		{"a test case source on the source field", sourceFile("[TestCaseSource(\"Cases\")]\n    "+cases, "string a"), "line 5: a test case or setup attribute on a member that is not a method"},
		{"a setup attribute on the source field", sourceFile("[SetUp]\n    "+cases, "string a"), "line 5: a test case or setup attribute on a member that is not a method"},
		{"an attribute on the source field", sourceFile("[System.ThreadStatic]\n    "+cases, "string a"), "line 5: a fixture file with an attribute the reader does not model"},
		{"a source in a nested type only", "using NUnit.Framework;\npublic class F\n{\n    class G { static object[] Cases = { new object[] { \"a\" } }; }\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: a fixture file that declares another type"},
		{"a source in a partial class with another part in the file", "using NUnit.Framework;\npublic partial class F\n{\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\npublic partial class F\n{\n    static object[] Cases = { new object[] { \"a\" } };\n}\n", "line 7: a fixture file that declares another type"},
		{"a source beside a type with no body", sourceFile(cases, "string a") + "public class TestCaseSourceAttribute(string name) : System.Attribute;\n", "line 9: a fixture file that declares another type"},
		{"a static test method", sourceFile(cases2("[TestCase(\"b\")]\n    public static void n(string b) { }"), "string a"), "line 7: " + shape},
		{"a source method that returns a value", strings.Replace(sourceFile(cases, "string a"), "public void m(string a) { }", "public int m(string a) { return 0; }", 1), "line 7: " + shape},
		{"a static constructor", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture() { Outer.Prepare(); }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + shape},
		{"reflection in a static constructor", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture()\n    {\n        ((object[])typeof(Fixture).GetField(\"Cases\").GetValue(null))[0] = new object[] { \"new\" };\n    }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + shape},
		{"a static field with no initializer", sourceFile(cases2("static int counter;"), "string a"), "line 6: " + shape},
		{"a static auto-property with an initializer", sourceFile(cases2("static int P { get; } = 1;"), "string a"), "line 6: " + shape},
		{"a static event with an initializer", sourceFile(cases2("static event System.Action E = () => { };"), "string a"), "line 6: " + shape},
		{"a module initializer", sourceFile(cases2("[System.Runtime.CompilerServices.ModuleInitializer]\n    internal static void Init() { }"), "string a"), "line 7: " + shape},
		{"a second static object[] field no source names", sourceFile(cases2(`static object[] Unused = { new object[] { "b" } };`), "string a"), "line 6: a static object[] field no test case source names"},
		{"a scalar element", sourceFile(`static object[] Cases = { "a" };`, "string a"), "line 5: " + element},
		{"a null element", sourceFile(`static object[] Cases = { null };`, "string a"), "line 5: " + element},
		{"another array as an element", sourceFile(`static object[] Cases = { new[] { "a" } };`, "string a"), "line 5: " + element},
		{"case data as an element", sourceFile(`static object[] Cases = { new TestCaseData("a") };`, "string a"), "line 5: " + element},
		{"cast case data as an element", sourceFile(`static object[] Cases = { (object)new TestCaseData("a") };`, "string a"), "line 5: " + element},
		{"wrapped case data as an element", sourceFile(`static object[] Cases = { (new TestCaseData("a")) };`, "string a"), "line 5: " + element},
		{"a call as an element", sourceFile(`static object[] Cases = { Rows.Make() };`, "string a, string b"), "line 5: " + element},
		{"a method group argument", sourceFile(`static object[] Cases = { new object[] { object.ReferenceEquals } };`, "object a"), "line 5: " + form},
		{"the Type.Missing sentinel", sourceFile(`static object[] Cases = { new object[] { "a", Type.Missing } };`, "string a, Type b = null"), "line 5: " + form},
		{"a null argument", sourceFile(`static object[] Cases = { new object[] { null } };`, "string a"), "line 5: " + form},
		{"a call argument", sourceFile(`static object[] Cases = { new object[] { Rows.Make() } };`, "Quality a"), "line 5: " + form},
		{"a number argument", sourceFile(`static object[] Cases = { new object[] { 1 } };`, "int a"), "line 5: " + form},
		{"a string for another parameter type", sourceFile(`static object[] Cases = { new object[] { "1" } };`, "int a"), "line 5: " + form},
		{"a member of another type", sourceFile(`static object[] Cases = { new object[] { Resolution.R480p } };`, "Quality a"), "line 5: " + form},
		{"a qualified member", sourceFile(`static object[] Cases = { new object[] { Qualities.Quality.SDTV } };`, "Quality a"), "line 5: " + form},
		{"a concatenated argument", sourceFile(`static object[] Cases = { new object[] { "a" + "b" } };`, "string a"), "line 5: " + form},
		{"a nested new argument", sourceFile(`static object[] Cases = { new object[] { new int[] { 1 } } };`, "int a"), "line 5: " + form},
		{"an argument for an object parameter", sourceFile(cases, "object a"), "line 5: " + form},
		{"too few arguments", sourceFile(cases, `string a, string b = "x"`), "line 5: a test case row whose arguments do not match its method's parameters"},
		{"an assignment in a source row of the wrong arity (malformed)", sourceFile(`static object[] Cases = { new object[] { x = "a", "b" } };`, "string a"), "line 5: a test case row whose arguments do not match its method's parameters"},
		{"too many arguments", sourceFile(`static object[] Cases = { new object[] { "a", Quality.SDTV } };`, "string a"), "line 5: a test case row whose arguments do not match its method's parameters"},
		{"a method with no parameters", sourceFile(`static object[] Cases = { };`, ""), "line 7: a test case source method with no parameters"},
		{"a params parameter", sourceFile(cases, "params string[] a"), "line 7: " + param},
		{"a ref parameter", sourceFile(cases, "ref string a"), "line 7: " + param},
		{"a nullable parameter", sourceFile(cases, "string? a"), "line 7: " + param},
		{"a qualified parameter type", sourceFile(cases, "System.String a"), "line 7: " + param},
		{"a generic parameter type", sourceFile(cases, "List<string> a"), "line 7: " + param},
		{"a source a method writes", sourceFile(cases2(`public void Reset() { Cases = null; }`), "string a"), "line 6: " + mention},
		{"a source a method writes on its own line", sourceFile(cases2("public void Reset()\n    {\n        Cases = null;\n    }"), "string a"), "line 8: " + mention},
		{"a source read in code", sourceFile(cases2(`private void Count() { Parse(Cases.Length); }`), "string a"), "line 6: " + mention},
		{"a parameter named like the source", sourceFile(cases, "string Cases"), "line 7: " + mention},
		{"a source named in a string", sourceFile(cases2(`private void Field() { typeof(F).GetField("Cases"); }`), "string a"), "line 6: " + mention},
		{"a source an interpolation hole assigns", sourceFile(cases2(`private void S() { Parse($"{Cases = new object[] { "old", "new" }}"); }`), "string a"), "line 6: a fixture file with an interpolated string"},
		{"a Unicode escape in a hole", sourceFile(cases2(`private void S() { Parse($"{C\u0061ses[0]}"); }`), "string a"), "line 6: a Unicode escape in an identifier is not read"},
		{"a formatting character in a hole", sourceFile(cases2("private void S() { Parse($\"{Ca\u200dses[0] = \"new\"}\"); }"), "string a"), "line 6: a formatting character in code is not read"},
	})
}
