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
        Parser.Other();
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

// TestExtractFixtureMembers: each spelling NUnit reads as its test case
// attribute marks the method right after it, each argument form the donors
// use is read, and the rows of one method never reach the next.
func TestExtractFixtureMembers(t *testing.T) {
	const src = `namespace Arr.Test;

using NUnit.Framework; using FluentAssertions;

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
        Parser.Parse(title).Should().Be(version);
    }

    private void second()
    {
        Parser.Other();
    }

    [TestCase("g")]
    public void third(string title) => throw null;

    [SetUp]
    public void Setup()
    {
        // nothing to set up
    }
}
`
	_, err := extractFixture([]byte(src))
	if err == nil || err.Error() != "line 25: a fixture member that is not a void method or a static object[] field" {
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
	if want := []string{"Parser.Parse", "title", ".Should", ".Be", "version"}; !slices.Equal(methods[0].Body, want) {
		t.Errorf("first's body = %q, want %q", methods[0].Body, want)
	}
}

// TestExtractFixtureSources: a TestCaseSource names a static object[] field
// of the class whose elements are new object[] rows, each argument a string
// literal for a string parameter or Type.Member for a parameter of an
// upstream value type; the rows join the method's own, two methods may share
// one, and a row may supply a parameter's default.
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

    public static object[] Names = { new object[] { "a", "b" } };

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
    public void names(string title, string expected = "none") { Parse(title); }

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

// refusalCase is a fixture file the reader refuses, with the refusal it must
// give: a line and fixed words.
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

// methodFile is a fixture file whose class F holds one method: its attribute
// lists at line 3, its head at line 4, then a body.
func methodFile(attrs, head string) string {
	return "public class F\n{\n    " + attrs + "\n    " + head + "\n    {\n        Parser.Parse(a);\n    }\n}\n"
}

// TestExtractFixtureRefuses: a member whose rows the reader cannot read
// whole, or that holds a producer of cases it cannot see, is refused with a
// line and fixed words.
func TestExtractFixtureRefuses(t *testing.T) {
	const void, two = "public void m(string a)", "public void m(string a, string b)"
	const shape = "a fixture member that is not a void method or a static object[] field"
	const form = "a test case argument in a form its parameter's type does not admit"
	const arity = "a test case row whose arguments do not match its method's parameters"
	const names = "an attribute that names TestCase in a form that is not read"
	const producer = "an attribute that makes test cases the reader cannot see"
	const other = "an attribute on a test case method is not read"
	const setup = "a setup method with parameters or a body is not read"
	checkRefusals(t, []refusalCase{
		{"rows with no method", "public class F\n{\n    [TestCase(\"a\")]\n}\n", "line 4: attributes with no member after them"},
		{"rows at the end of the file", `[TestCase("a")]`, "line 1: attributes with no member after them"},
		{"rows before a lone semicolon", "public class F\n{\n    [TestCase(\"a\")]\n    ;\n}\n", "line 4: " + shape},
		{"unterminated attribute", `[TestCase("a"`, "line 1: an unterminated attribute list"},
		{"unterminated body", `public class F { [TestCase("a")] public void m() { x`, "line 1: an unterminated block"},
		{"conditional compilation", "#if DEBUG\nstatic void Log() { }\n#endif\n" + methodFile(`[TestCase("a")]`, void), "line 1: conditional compilation is not read"},
		{"a } that closes nothing", "}", "line 1: a } that closes no block"},
		{"a top-level statement", "System.Console.WriteLine(\"setup\");\n" + methodFile(`[TestCase("a")]`, void), "line 1: a statement or member outside a type"},
		{"a test method outside every type", "using NUnit.Framework;\n[TestCase(\"a\")]\nvoid m(string a) { }\n", "line 3: a statement or member outside a type"},
		{"an alias", "using TC = NUnit.Framework.TestCaseAttribute;\n" + methodFile(`[TC("a")]`, void), "line 1: a using alias in a fixture file is not read"},
		{"a verbatim TestCase", methodFile(`[@TestCase("a")]`, void), "line 3: " + names},
		{"a verbatim TestCaseSource", methodFile(`[@TestCaseSource(nameof(Cases))]`, void), "line 3: " + names},
		{"a qualification NUnit does not use", methodFile(`[Framework.TestCase("a")]`, void), "line 3: " + names},
		{"a global TestCaseSource outside NUnit", methodFile(`[global::TestCaseSource("Cases")]`, void), "line 3: " + names},
		{"an attribute target", methodFile(`[method: TestCase("a")]`, void), "line 3: an attribute target is not read"},
		{"an assembly attribute", "[assembly: Explicit]\n" + methodFile(`[TestCase("a")]`, void), "line 1: an attribute target is not read"},
		{"Theory", methodFile(`[Theory]`, void), "line 3: " + producer},
		{"Combinatorial with a test case", methodFile(`[TestCase("a")] [Combinatorial]`, void), "line 3: " + producer},
		{"a Values parameter", methodFile(`[Test]`, `public void m([Values("a", "b")] string a)`), "line 4: " + producer},
		{"a Values parameter beside a test case", methodFile(`[TestCase("a")]`, `public void m(string a, [ValuesAttribute(1, 2)] int b)`), "line 4: " + producer},
		{"a Random parameter on a helper", methodFile(``, `private void m([Random(1, 9, 3)] int a)`), "line 4: " + producer},
		{"a Values parameter after another list", methodFile(`[Test]`, `public void m([NotNull][Values(1, 2)] int a)`), "line 4: " + producer},
		{"a Values parameter of a method named async", methodFile(`[Test]`, `public void async([Values(1, 2)] int a)`), "line 4: " + producer},
		{"a Values parameter after a tuple return", methodFile(`[Test]`, `public (int, int) m([Values(1, 2)] int a)`), "line 4: " + producer},
		{"a test case on a parameter", methodFile(``, `public void m([TestCase("a")] string a)`), "line 4: a test case attribute on a parameter is not read"},
		{"another attribute on a test case method", methodFile(`[TestCase("a")] [SetCulture("en-US")]`, void), "line 3: " + other},
		{"Ignore on a test case method", methodFile(`[TestCase("a")] [Ignore("flaky")]`, void), "line 3: " + other},
		{"a setup attribute on a test case method", methodFile(`[TestCase("a")] [SetUp]`, void), "line 3: " + other},
		{"a Test with arguments", methodFile(`[TestCase("a")] [Test(Description = "x")]`, void), "line 3: a fixture, test or setup attribute with arguments is not read"},
		{"a source in another type", methodFile(`[TestCaseSource(typeof(Sources), nameof(Sources.Cases))]`, void), "line 3: a test case source named other than by nameof(Name) or a string"},
		{"a source with a qualified name", methodFile(`[TestCaseSource(nameof(Other.Cases))]`, void), "line 3: a test case source named other than by nameof(Name) or a string"},
		{"a concatenated argument", methodFile(`[TestCase("a" + "b")]`, void), "line 3: " + form},
		{"a named string argument", methodFile(`[TestCase("a", Description = "b")]`, two), "line 3: " + form},
		{"a named test case property", methodFile(`[TestCase("a", ExpectedResult = true)]`, "public void m(string a, bool b)"), "line 3: " + form},
		{"an interpolated argument", methodFile(`[TestCase($"a{b}")]`, void), "line 3: " + form},
		{"a generic argument", methodFile(`[TestCase(typeof(List<int>))]`, void), "line 3: " + form},
		{"an empty argument", methodFile(`[TestCase("a",)]`, two), "line 3: " + form},
		{"a char argument", methodFile(`[TestCase('x')]`, void), "line 3: " + form},
		{"an array argument", methodFile(`[TestCase(new[] { "a", "b" })]`, void), "line 3: " + form},
		{"a number for a string", methodFile(`[TestCase(1)]`, void), "line 3: " + form},
		{"a string for an int", methodFile(`[TestCase("1")]`, "public void m(int a)"), "line 3: " + form},
		{"true for an int", methodFile(`[TestCase(true)]`, "public void m(int a)"), "line 3: " + form},
		{"a negative number", methodFile(`[TestCase(-1)]`, "public void m(int a)"), "line 3: " + form},
		{"a hexadecimal number", methodFile(`[TestCase(0x1)]`, "public void m(int a)"), "line 3: " + form},
		{"a number past int", methodFile(`[TestCase(2147483648)]`, "public void m(int a)"), "line 3: " + form},
		{"null for a bool", methodFile(`[TestCase(null)]`, "public void m(bool a)"), "line 3: " + form},
		{"a comparison", methodFile(`[TestCase(Max == 3)]`, "public void m(bool a)"), "line 3: " + form},
		{"an argument for another parameter type", methodFile(`[TestCase("a")]`, "public void m(Language a)"), "line 3: " + form},
		{"an inline row short by one", methodFile(`[TestCase("a")]`, two), "line 3: " + arity},
		{"an inline row long by one", methodFile(`[TestCase("a", "b")]`, void), "line 3: " + arity},
		{"an inline row that leans on a default (audit)", methodFile(`[TestCase("Movie")]`, `public void m(string title, string expected = "Group")`), "line 3: " + arity},
		{"a params parameter", methodFile(`[TestCase("a")]`, "public void m(params string[] a)"), "line 4: a test case method parameter that is not read"},
		{"a private test case method", methodFile(`[TestCase("a")]`, "private void m(string a)"), "line 4: test cases on a method that is not public"},
		{"a test case on a property", methodFile(`[TestCase("a")]`, "public int P"), "line 4: " + shape},
		{"a test case method that returns a value", methodFile(`[TestCase("a")]`, "public int m(string a)"), "line 4: " + shape},
		{"a tuple return", methodFile(`[TestCase("a")]`, "public (int, int) m(string a)"), "line 4: " + shape},
		{"an async void test case method", methodFile(`[TestCase("a")]`, "public async void m(string a)"), "line 4: " + shape},
		{"a test case method that returns a Task", methodFile(`[TestCase("a")]`, "public Task m(string a)"), "line 4: " + shape},
		{"a test case method that returns a Task of a value", methodFile(`[TestCase("a")]`, "public Task<int> m(string a)"), "line 4: " + shape},
		{"a static test case method", methodFile(`[TestCase("a")]`, "public static void m(string a)"), "line 4: " + shape},
		{"a generic method", methodFile(`[TestCase("a")]`, "public void m<T>(string a)"), "line 4: " + shape},
		{"a constraint after the parameters", methodFile(`[TestCase("a")]`, "public void m(string a) where T : class"), "line 4: " + shape},
		{"a constructor", methodFile(``, "public F()"), "line 4: " + shape},
		{"an override", methodFile(``, "public override void Setup()"), "line 4: " + shape},
		{"an explicit interface implementation", methodFile(``, "void System.IDisposable.Dispose()"), "line 4: " + shape},
		{"a static helper", methodFile(``, "private static void Helper()"), "line 4: " + shape},
		{"an operator", methodFile(``, "public static bool operator ==(F a, F b)"), "line 4: " + shape},
		{"a field", "public class F\n{\n    private int count;\n}\n", "line 3: " + shape},
		{"a property", "public class F\n{\n    public int P { get; set; }\n}\n", "line 3: " + shape},
		{"an indexer", "public class F\n{\n    public string this[int i] => \"\";\n}\n", "line 3: " + shape},
		{"a constant", "public class F\n{\n    const int Max = 3;\n}\n", "line 3: " + shape},
		{"a setup with a body", methodFile(`[SetUp]`, "public void S()"), "line 3: " + setup},
		{"a one-time setup with parameters", "public class F\n{\n    [OneTimeSetUp]\n    public void S(int a) { }\n}\n", "line 3: " + setup},
	})
}

// inlineFile is a fixture file whose class F holds members at line 5, then
// the method m at line 7 with a row at line 6.
func inlineFile(members string) string {
	return "using NUnit.Framework;\n[TestFixture]\npublic class F\n{\n    " + members + "\n    [TestCase(\"a\")]\n    public void m(string a) { }\n}\n"
}

// TestExtractFixtureRefusesFiles: a file is read only when it alone decides
// which rows NUnit runs: one plain class named like no attribute, NUnit's
// using directive and no using static one, only the modeled attributes, no
// [ but theirs and [], no interpolated string, and every static object[]
// field a test case source.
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
		{"Ignore on the class", strings.Replace(src, "[TestFixture]", "[Ignore(\"broken\")]", 1), "line 2: " + unmodeled},
		{"Explicit on the class", strings.Replace(src, "[TestFixture]", "[TestFixture, Explicit]", 1), "line 2: " + unmodeled},
		{"Platform on a helper", inlineFile("[Platform(\"Win\")]\n    private void Helper() { }"), "line 5: " + unmodeled},
		{"Category on the class", strings.Replace(src, "[TestFixture]", "[Category(\"parser\")]", 1), "line 2: " + unmodeled},
		{"a fixture source", strings.Replace(src, "[TestFixture]", "[TestFixtureSource(\"Args\")]", 1), "line 2: " + unmodeled},
		{"a parameter attribute", inlineFile("private void Helper([NotNull] string a) { }"), "line 5: " + unmodeled},
		{"a verbatim modeled name without its suffix", inlineFile("[@Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"a modeled name outside NUnit", inlineFile("[Vendor.Testing.Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"a modeled name under part of NUnit's path", inlineFile("[Framework.Test]\n    public void n() { }"), "line 5: " + unmodeled},
		{"an attribute on a static object[] field", inlineFile("[ThreadStatic]\n    static object[] Cases = { new object[] { \"b\" } };"), "line 5: " + unmodeled},
		{"a TestFixture with arguments", strings.Replace(src, "[TestFixture]", "[TestFixture(1)]", 1), "line 2: a fixture, test or setup attribute with arguments is not read"},
		{"a TestFixture with a named Ignore", strings.Replace(src, "[TestFixture]", "[TestFixture(Ignore = \"x\")]", 1), "line 2: a fixture, test or setup attribute with arguments is not read"},
		{"no using NUnit.Framework directive", strings.Replace(src, "using NUnit.Framework;", "using MyTests;", 1), "line 3: a fixture file with no using NUnit.Framework directive"},
		{"a partial class", strings.Replace(src, "public class F", "public partial class F", 1), "line 3: " + plain},
		{"an abstract class", strings.Replace(src, "public class F", "public abstract class F", 1), "line 3: " + plain},
		{"a generic class", strings.Replace(src, "public class F", "public class F<T>", 1), "line 3: " + plain},
		{"a class with a primary constructor", strings.Replace(src, "public class F", "public class F(int seed)", 1), "line 3: " + plain},
		{"a struct", strings.Replace(src, "public class F", "public struct F", 1), "line 3: " + plain},
		{"a record", strings.Replace(src, "public class F", "public record F", 1), "line 3: " + plain},
		{"a class named like a test case attribute (audit)", strings.Replace(src, "public class F", "public class TestCaseAttribute : System.Attribute", 1), "line 3: " + named},
		{"a class named like a fixture attribute without its suffix", strings.Replace(src, "public class F", "public class TestFixture", 1), "line 3: " + named},
		{"a class with a doubled suffix", strings.Replace(src, "public class F", "public class TestCaseAttributeAttribute : System.Attribute", 1), "line 3: " + named},
		{"an interpolated string", inlineFile("private void Log() { Parser.Parse($\"x\"); }"), "line 5: a fixture file with an interpolated string"},
		{"an index in a body", inlineFile("private void Log() { Parser.Parse(Parser.Names[0]); }"), "line 5: " + bracket},
		{"an attribute on a local function", inlineFile("private void Log() { [SetUp] void Local() { } Local(); }"), "line 5: " + bracket},
		{"a static object[] field no source names", inlineFile("static object[] Unused = { new object[] { \"b\" } };"), "line 5: a static object[] field no test case source names"},
	})
}

// sourceFile is a fixture file whose class F holds members, which start at
// line 5, then the method m with params that a TestCaseSource of Cases marks.
func sourceFile(members, params string) string {
	return "using NUnit.Framework;\n[TestFixture]\npublic class F\n{\n    " + members + "\n    [TestCaseSource(nameof(Cases))]\n    public void m(" + params + ") { }\n}\n"
}

// TestExtractFixtureRefusesSources: a source is read only when the file
// alone decides its rows. A row NUnit would not pass as written, a source
// field the file does not hold or mentions again, and a member that could
// run code while NUnit reads the field are refused with a line and fixed
// words.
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
		{"a source field of another array type (audit)", sourceFile(`static string[] Cases = { "a" };`, "string a"), "line 5: " + shape},
		{"a source field of a collection expression (audit)", sourceFile(`static object[] Cases = [new object[] { "a" }];`, "string a"), "line 5: " + shape},
		{"a source that joins another array", sourceFile(`static object[] Cases = new object[] { new object[] { "a" } }.Concat(More).ToArray();`, "string a"), "line 6: a test case source whose initializer is not one array"},
		{"an empty source element", sourceFile(`static object[] Cases = { , };`, "string a"), "line 6: an empty test case source element"},
		{"a source in a nested type only", "using NUnit.Framework;\npublic class F\n{\n    class G { static object[] Cases = { new object[] { \"a\" } }; }\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: a fixture file that declares another type"},
		{"a source in a partial class with another part in the file", "using NUnit.Framework;\npublic partial class F\n{\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\npublic partial class F\n{\n    static object[] Cases = { new object[] { \"a\" } };\n}\n", "line 7: a fixture file that declares another type"},
		{"a source beside a type with no body", sourceFile(cases, "string a") + "public class TestCaseSourceAttribute(string name) : System.Attribute;\n", "line 9: a fixture file that declares another type"},
		{"a static test method", sourceFile(cases2("[TestCase(\"b\")]\n    public static void n(string b) { }"), "string a"), "line 7: " + shape},
		{"a source method that returns a value", strings.Replace(sourceFile(cases, "string a"), "public void m(", "public int m(", 1), "line 7: " + shape},
		{"a source method that returns a task by reference", strings.Replace(sourceFile(cases, "string a"), "public void m(", "public ref Task m(", 1), "line 7: " + shape},
		{"a static constructor (audit)", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture() { Outer.Prepare(); }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + shape},
		{"reflection in a static constructor (audit)", "using NUnit.Framework;\npublic class Fixture\n{\n    public static readonly object[] Cases = { new object[] { \"old\" } };\n    static Fixture()\n    {\n        ((object[])typeof(Fixture).GetField(\"Cases\").GetValue(null))[0] = new object[] { \"new\" };\n    }\n    [TestCaseSource(nameof(Cases))]\n    public void M(string title) { }\n}\n", "line 5: " + shape},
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
		{"a call as an element (audit)", sourceFile(`static object[] Cases = { Rows.Make() };`, "string a, string b"), "line 5: " + element},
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
		{"too few arguments", sourceFile(cases, "string a, Quality b"), "line 5: a test case row whose arguments do not match its method's parameters"},
		{"too many arguments", sourceFile(`static object[] Cases = { new object[] { "a", Quality.SDTV } };`, "string a"), "line 5: a test case row whose arguments do not match its method's parameters"},
		{"a method with no parameters", sourceFile(cases, ""), "line 7: a test case source method with no parameters"},
		{"a params parameter", sourceFile(cases, "params string[] a"), "line 7: " + param},
		{"a ref parameter", sourceFile(cases, "ref string a"), "line 7: " + param},
		{"a nullable parameter", sourceFile(cases, "string? a"), "line 7: " + param},
		{"a qualified parameter type", sourceFile(cases, "System.String a"), "line 7: " + param},
		{"a generic parameter type", sourceFile(cases, "List<string> a"), "line 7: " + param},
		{"a source a method writes", sourceFile(cases2(`public void Reset() { Cases = null; }`), "string a"), "line 7: " + mention},
		{"a source read in code", sourceFile(cases2(`private void Count() { Parse(Cases.Length); }`), "string a"), "line 7: " + mention},
		{"a parameter named like the source", sourceFile(cases, "string Cases"), "line 6: " + mention},
		{"a source named in a string", sourceFile(cases2(`private void Field() { typeof(F).GetField("Cases"); }`), "string a"), "line 7: " + mention},
		{"a source an interpolation hole assigns", sourceFile(cases2(`private void S() { Parse($"{Cases = new object[] { "old", "new" }}"); }`), "string a"), "line 6: a fixture file with an interpolated string"},
		{"a Unicode escape in a hole", sourceFile(cases2(`private void S() { Parse($"{C\u0061ses[0]}"); }`), "string a"), "line 6: a Unicode escape in an identifier is not read"},
		{"a formatting character in a hole (audit)", sourceFile(cases2("private void S() { Parse($\"{Ca\u200dses[0] = \"new\"}\"); }"), "string a"), "line 6: a formatting character in code is not read"},
	})
}
