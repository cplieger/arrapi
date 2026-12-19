package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestExtractFixture(t *testing.T) {
	const src = `public class F
{
    [TestCase("Movie (2020) [Group]", "Group")]
    [TestCase(@"C:\Movies\Movie ""Cut"".mkv",
              null)]
    [TestCase("Movie \u00EB", -1)]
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
		`["Movie ë",{"code":"-1"}]`,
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

using NUnit.Framework;

[TestFixture]
public class F : CoreTest<Parser>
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
    public async Task first(string title, object expected)
    {
        await Parser.Parse(title).Should().BeAsync(expected);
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
	if want := []string{"await", "Parser.Parse", "title", ".Should", ".BeAsync", "expected"}; !slices.Equal(methods[0].Body, want) {
		t.Errorf("first's body = %q, want %q", methods[0].Body, want)
	}
}

// TestExtractFixtureSources: a TestCaseSource names a static object[] field
// of the file, before or after the method, and each of its elements is one
// row: new object[] { ... } holds the arguments, any other element is the
// one argument.
func TestExtractFixtureSources(t *testing.T) {
	const src = `public class F
{
    public static object[] Pairs =
    {
        new object[] { "SD TV", Quality.SDTV },
        new object[] { "480p WEB-DL",  Quality.WEBDL480p },
    };

    [Test]
    [TestCaseSource(nameof(Pairs))]
    [TestCase("x", Quality.DVD)]
    public void pairs(string title, Quality quality)
    {
        var name = string.Format("My series {0}", title);
    }

    [TestCaseSource("Singles")]
    public void singles(Quality quality) { Parse(quality); }

    private static readonly object[] Singles = new object[] { Quality.SDTV, "a", null, };

    public static object[] Trailing = { new object[] { "x", Quality.SDTV, }, };

    [TestCaseSource(nameof(Trailing))]
    public void trailing(string title, [NotNull] Quality quality) { Parse(title); }

    private static readonly string[] Kept = Keep(["title"]);
}
`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 3 || methods[0].Name != "pairs" || methods[1].Name != "singles" || methods[2].Name != "trailing" {
		t.Fatalf("methods = %+v", methods)
	}
	if got, want := rows(t, methods[0]), []string{`["x",{"code":"Quality.DVD"}]`, `["SD TV",{"code":"Quality.SDTV"}]`, `["480p WEB-DL",{"code":"Quality.WEBDL480p"}]`}; !slices.Equal(got, want) {
		t.Errorf("pairs' cases = %q, want %q", got, want)
	}
	if got, want := rows(t, methods[1]), []string{`[{"code":"Quality.SDTV"}]`, `["a"]`, `[null]`}; !slices.Equal(got, want) {
		t.Errorf("singles' cases = %q, want %q", got, want)
	}
	if got, want := rows(t, methods[2]), []string{`["x",{"code":"Quality.SDTV"}]`}; !slices.Equal(got, want) {
		t.Errorf("trailing's cases = %q, want %q", got, want)
	}
}

// TestExtractFixtureTypes: an index after a field's initializer is no
// member, and a comparison in an argument is code.
func TestExtractFixtureTypes(t *testing.T) {
	const src = `public class F
{
    [TestCaseSource("Cases")]
    [TestCase("b", Max == 3)]
    public void m(string a, bool b) { Parse(a); }

    private static readonly string Kept = new[] { "x" }[0];

    static object[] Cases = { "a" };
}
`
	methods, err := extractFixture([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 1 {
		t.Fatalf("methods = %+v", methods)
	}
	if got, want := rows(t, methods[0]), []string{`["b",{"code":"Max == 3"}]`, `["a"]`}; !slices.Equal(got, want) {
		t.Errorf("cases = %q, want %q", got, want)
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
		{"a generic method", method(`[TestCase("a")]`, "public void m<T>(string a)"), "line 4: test cases on a member that is not a method of the form read"},
		{"a constraint after the parameters", method(`[TestCase("a")]`, "public void m(string a) where T : class"), "line 4: test cases on a member that is not a method of the form read"},
		{"a test case on a property", method(`[TestCase("a")]`, "public int P"), "line 4: test cases on a member that is not a method of the form read"},
		{"a test case on a parameter", method(``, `public void m([TestCase("a")] string a)`), "line 4: a test case attribute on a parameter is not read"},
		{"conditional compilation", "#if DEBUG\nstatic void Log() { }\n#endif\n" + method(`[TestCase("a")]`, void), "line 1: conditional compilation is not read"},
		{"a } that closes nothing", "}", "line 1: a } that closes no block"},
		{"a source the file does not declare", method(`[TestCaseSource(nameof(Cases))]`, void), "line 3: a test case source that is not one static object[] field of its type"},
		{"a source that is not static", "public class F\n{\n    public object[] Cases = { \"a\" };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: a test case source that is not one static object[] field of its type"},
		{"a source in another type", method(`[TestCaseSource(typeof(Sources), nameof(Sources.Cases))]`, void), "line 3: a test case source that is not read"},
		{"a source with a qualified name", method(`[TestCaseSource(nameof(Other.Cases))]`, void), "line 3: a test case source that is not read"},
		{"a source that joins another array", "public class F\n{\n    static object[] Cases = new object[] { \"a\" }.Concat(More).ToArray();\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: a test case source whose initializer is not one array"},
		{"a source in a nested type only", "public class F\n{\n    class G { static object[] Cases = { \"a\" }; }\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: a test case source that is not one static object[] field of its type"},
		{"a source element that is another array", "public class F\n{\n    static object[] Cases = { new[] { Quality.SDTV } };\n    [TestCaseSource(\"Cases\")]\n    public void m(Quality a) { }\n}\n", "line 3: a test case source element that is not read"},
		{"a source element of case data", "public class F\n{\n    static object[] Cases = { new TestCaseData(\"a\") };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 3: a test case source element that is not read"},
		{"a named test case property", method(`[TestCase("a", ExpectedResult = true)]`, void), "line 3: a named test case property is not read"},
		{"a Values parameter after another list", method(`[Test]`, `public void m([NotNull][Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a global TestCaseSource outside NUnit", method(`[global::TestCaseSource("Cases")]`, void), "line 3: an attribute that names TestCase in a form that is not read"},
		{"a cast case data element", "public class F\n{\n    static object[] Cases = { (object)new TestCaseData(\"a\") };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 3: a test case source element that is not read"},
		{"a Values parameter of a method named async", method(`[Test]`, `public void async([Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a wrapped case data element", "public class F\n{\n    static object[] Cases = { (new TestCaseData(\"a\")) };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 3: a test case source element that is not read"},
		{"an empty source element", "public class F\n{\n    static object[] Cases = { , };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 4: an empty test case source element"},
		{"a Values parameter after a tuple return", method(`[Test]`, `public (int, int) m([Values(1, 2)] int a)`), "line 4: an attribute that makes test cases the reader cannot see"},
		{"a top-level statement", "System.Console.WriteLine(\"setup\");\n" + method(`[TestCase("a")]`, void), "line 1: a statement or member outside a type"},
		{"a test method outside every type", "using NUnit.Framework;\n[TestCase(\"a\")]\nvoid m(string a) { }\n", "line 3: a statement or member outside a type"},
		{"a source a static constructor assigns", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static F() { Cases = new object[] { \"old\", \"new\" }; }\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 6: a test case source named outside its declaration and attributes"},
		{"a source a nested helper assigns", "using NUnit.Framework;\npublic class F\n{\n    private static object[] Cases = { \"old\" };\n    static F() { Setup.AddCases(); }\n    private static class Setup\n    {\n        internal static void AddCases() { Cases = new object[] { \"old\", \"new\" }; }\n    }\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 10: a test case source named outside its declaration and attributes"},
		{"a source whose element is written", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static F() { Cases[0] = \"new\"; }\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 6: a test case source named outside its declaration and attributes"},
		{"a source a constructor initializer assigns", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static F() { _ = new F(); }\n    public F() : this(Cases = new object[] { \"old\", \"new\" }) { }\n    private F(object[] rows) { }\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 8: a test case source named outside its declaration and attributes"},
		{"a source an interpolation hole assigns", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static string S = $\"{Cases = new object[] { \"old\", \"new\" }}\";\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 6: a test case source named outside its declaration and attributes"},
		{"a source read in code", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static int Count = Cases.Length;\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 6: a test case source named outside its declaration and attributes"},
		{"a same-named field of another type", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"a\" };\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n    public class Other { static object[] Cases = { \"other\" }; }\n}\n", "line 5: a test case source named outside its declaration and attributes"},
		{"a same-named field of a type with type parameters", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"a\" };\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\npublic class F<T> { static object[] Cases = { \"other arity\" }; }\n", "line 5: a test case source named outside its declaration and attributes"},
		{"a source of a partial type", "using NUnit.Framework;\npublic partial class F\n{\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\npublic partial class F\n{\n    static object[] Cases = { \"a\" };\n}\n", "line 4: a test case source of a partial type"},
		{"a source beside an interpolated string with a Unicode escape", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { \"old\" };\n    static string S = $\"{C\\u0061ses[0] = \"new\"}\";\n    [TestCaseSource(nameof(Cases))]\n    public void m(string a) { }\n}\n", "line 6: a test case source named outside its declaration and attributes"},
		{"a nested new in a row's arguments", "using NUnit.Framework;\npublic class F\n{\n    static object[] Cases = { new object[] { new int[] { 1 } } };\n    [TestCaseSource(nameof(Cases))]\n    public void m(int[] a) { }\n}\n", "line 4: a test case source element that is not read"},
		{"a source element that is not one literal", "public class F\n{\n    static object[] Cases = { new object[] { \"a\" + \"b\" } };\n    [TestCaseSource(\"Cases\")]\n    public void m(string a) { }\n}\n", "line 3: a test case argument is not one literal"},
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
