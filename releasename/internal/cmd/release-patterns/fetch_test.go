package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
)

// inType puts src in a class P, its first line on P's line, so its
// declarations are P's members and keep their line numbers.
func inType(src string) string { return "class P { " + src + "\n}\n" }

// extract reads symbol, a member of P, from src put in P.
func extract(src, symbol, kind string) (csSymbol, error) {
	return extractSymbol([]byte(inType(src)), &symbolDecl{Symbol: symbol, Kind: kind, Owner: "P"})
}

// extractIn reads s's declaration from src.
func extractIn(src string, s symbolDecl) (csSymbol, error) {
	return extractSymbol([]byte(src), &s)
}

// regexIn is the regex symbol L of owner.
func regexIn(owner string) symbolDecl { return symbolDecl{Symbol: "L", Kind: kindRegex, Owner: owner} }

func TestExtractSymbol(t *testing.T) {
	const src = `
// Regex Commented = new(@"no");
/* HashSet<string> Block = new() { "no" }; */
private static readonly Regex Quoted = new(@"a""b\d", RegexOptions.IgnoreCase | RegexOptions.Compiled);
private static readonly Regex Escaped = new Regex("c\\d\u00e9", RegexOptions.None);
internal static readonly RegexReplace Clean = new(@"-x$", string.Empty, RegexOptions.IgnoreCase);
internal static readonly RegexReplace Literal = new(@"y", "z", RegexOptions.IgnoreCase);
private static readonly Regex Joined = new(@"^.+?" + Other, RegexOptions.IgnoreCase);
private static readonly HashSet<string> Set = new HashSet<string>() { ".par2", ".nzb" };
private static readonly Dictionary<string, Quality> Keys = new(StringComparer.OrdinalIgnoreCase)
{
    // Unknown
    { ".webm", Quality.Unknown },
    { ".m2ts", Quality.Bluray720p },
};
public enum Source { UNKNOWN = 0, CAM, DVD = 5, TV }
`
	t.Run("verbatim string and options", func(t *testing.T) {
		s, err := extract(src, "Quoted", "regex")
		if err != nil || s.pattern != `a"b\d` || !slices.Equal(s.options, []string{"IgnoreCase", "Compiled"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("regular string escapes", func(t *testing.T) {
		s, err := extract(src, "Escaped", "regex")
		if err != nil || s.pattern != `c\dé` {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("replace with string.Empty", func(t *testing.T) {
		s, err := extract(src, "Clean", "replace")
		if err != nil || s.pattern != `-x$` || s.replacement != "" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("replace with a literal", func(t *testing.T) {
		s, err := extract(src, "Literal", "replace")
		if err != nil || s.replacement != "z" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a concatenated pattern is refused", func(t *testing.T) {
		if _, err := extract(src, "Joined", "regex"); err == nil {
			t.Errorf("no error")
		}
	})
	t.Run("hash set", func(t *testing.T) {
		s, err := extract(src, "Set", "list")
		if err != nil || !slices.Equal(s.values, []string{".par2", ".nzb"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("dictionary keys", func(t *testing.T) {
		s, err := extract(src, "Keys", "list")
		if err != nil || !slices.Equal(s.values, []string{".webm", ".m2ts"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("enum values count on", func(t *testing.T) {
		s, err := extract(src, "Source", "enum")
		want := []enumMember{{"UNKNOWN", 0}, {"CAM", 1}, {"DVD", 5}, {"TV", 6}}
		if err != nil || !slices.Equal(s.members, want) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	for _, name := range []string{"Commented", "Block"} {
		t.Run("a commented declaration is absent: "+name, func(t *testing.T) {
			if _, err := extract(src, name, "regex"); !errors.Is(err, errRenamed) {
				t.Errorf("got %v, want renamed or removed", err)
			}
		})
	}
	t.Run("a declaration of another type is absent", func(t *testing.T) {
		if _, err := extract(src, "Set", "regex"); !errors.Is(err, errRenamed) {
			t.Errorf("got %v, want renamed or removed", err)
		}
	})
	t.Run("raw string literals are refused", func(t *testing.T) {
		if _, err := extract(`Regex R = new("""x""");`, "R", "regex"); err == nil {
			t.Errorf("no error")
		}
	})
	t.Run("a comparer and a trailing comma", func(t *testing.T) {
		s, err := extract(`HashSet<string> L = new(StringComparer.OrdinalIgnoreCase) { ".mkv", ".avi", };`, "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv", ".avi"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a string that holds a brace is an entry", func(t *testing.T) {
		s, err := extract(`HashSet<string> L = new() { ".mkv", "}", ".avi" };`, "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv", "}", ".avi"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a character past U+FFFF as its two UTF-16 halves", func(t *testing.T) {
		s, err := extract(`Regex L = new("a\uD83D\uDE00b");`, "L", "regex")
		if err != nil || s.pattern != "a\U0001F600b" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("an interpolated string is one token, holes and all", func(t *testing.T) {
		src := `string M() => $"tt{id.Replace("tt", "").PadLeft(7, '0')}{{x}}{new[] { "}" }.Length}"; HashSet<string> L = new() { ".mkv" };`
		s, err := extract(src, "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
}

// TestExtractSymbolRefusesWhatItDoesNotRead: a declaration in a shape the
// reader does not model is refused, never read in part, with a line and
// fixed words.
func TestExtractSymbolRefusesWhatItDoesNotRead(t *testing.T) {
	for _, c := range []struct{ name, kind, src, want string }{
		{"an entry that is a name", "list", `HashSet<string> L = new() { ".mkv", Other };`, "line 1: an entry is not one string literal"},
		{"a concatenated entry", "list", `HashSet<string> L = new() { ".m" + "kv" };`, "line 1: the text after an entry is not read"},
		{"a collection argument", "list", `HashSet<string> L = new(Other) { ".mkv" };`, "line 1: a constructor argument is not read"},
		{"an upper-case entry", "list", `HashSet<string> L = new() { ".MKV" };`, "line 1: an entry is not lower case"},
		{"a dictionary entry that is no pair", "list", `Dictionary<string, Quality> L = new() { ".mkv" };`, "line 1: an entry is not { key, value }"},
		{"a dictionary value that is no name", "list", `Dictionary<string, Quality> L = new() { { ".mkv", "x" } };`, "line 1: the value of an entry is not a name"},
		{"a dictionary value that is an expression", "list", `Dictionary<string, Quality> L = new() { { ".mkv", new Quality() } };`, `line 1: expected "}"`},
		{"another constructed type", "list", `HashSet<string> L = new List<string>() { ".mkv" };`, "line 1: constructs another type than the declared one"},
		{"another constructed dictionary", "list", `Dictionary<string, Quality> L = new Dictionary<string, Other>() { };`, "line 1: constructs another type than the declared one"},
		{"another constructed regex", "regex", `Regex L = new Other(@"x");`, "line 1: constructs another type than the declared one"},
		{"a symbol declared twice", "list", "HashSet<string> L = new() { \".mkv\" };\nHashSet<string> L = new() { \".avi\" };", "line 2: declared more than once"},
		{"a qualified type beside a nested helper's field", "regex", "System.Text.RegularExpressions.Regex L = new(@\"x\");\nclass Helper { static readonly Regex L = new(@\"y\"); }", "renamed or removed"},
		{"a method of the same name", "regex", "static readonly Regex L = new(@\"x\");\nstatic string L(string s) { return s; }", "line 2: declared more than once"},
		{"a generic method beside a nested helper's field", "regex", "static Regex L<T>() => new(@\"x\");\nclass Helper { static readonly Regex L = new(@\"y\"); }", "line 1: declared in a form that is not read"},
		{"two variables in one field", "regex", `static readonly Regex L, Other = new(@"x");`, "line 1: declared in a form that is not read"},
		{"a later variable with no initializer beside a nested helper's field", "regex", "static Regex Other = new(@\"a\"), L;\nclass Helper { static readonly Regex L = new(@\"y\"); }", "renamed or removed"},
		{"a later variable after an initializer block beside a nested helper's field", "regex", "static Regex[] Other = new[] { new Regex(@\"a\") }, L = new(@\"x\");\nclass Helper { static readonly Regex L = new(@\"y\"); }", "renamed or removed"},
		{"a later variable after a lambda beside a nested helper's field", "regex", "static Func<Regex> Other = () => new Regex(@\"a\"), L;\nclass Helper { static readonly Regex L = new(@\"y\"); }", "renamed or removed"},
		{"a sibling variable after the field", "regex", `static readonly Regex L = new(@"x"), Helper = new(@"z");`, `line 1: expected ";"`},
		{"a sibling after a comparison in the field's initializer", "regex", `static readonly Regex L = new(Limit < 8 ? "x" : "y"), Helper = new(@"z");`, "line 1: the pattern is not one string literal"},
		{"a property with an expression body", "regex", `static Regex L => new(@"x");`, "line 1: declared in a form that is not read"},
		{"a call after the initializer", "list", `HashSet<string> L = new() { ".mkv" }.Concat(Other).ToHashSet();`, `line 1: expected ";"`},
		{"a culture comparer", "list", `HashSet<string> L = new(StringComparer.CurrentCulture) { ".mkv" };`, "line 1: a constructor argument is not read"},
		{"a call after the constructor", "regex", `Regex L = new(@"x", RegexOptions.IgnoreCase).Something;`, `line 1: expected ";"`},
		{"options as two arguments", "regex", `Regex L = new(@"x", RegexOptions.IgnoreCase, RegexOptions.Compiled);`, "line 1: the options are not RegexOptions members joined by |"},
		{"a dangling option bar", "regex", `Regex L = new(@"x", RegexOptions.IgnoreCase | );`, "line 1: the options are not RegexOptions members joined by |"},
		{"an interpolated pattern", "regex", `Regex L = new($"x{y}");`, "line 1: the pattern is not one string literal"},
		{"half of a character", "regex", `Regex L = new("\uD83D");`, "line 1: a string holds a lone surrogate"},
		{"a UTF-8 pattern", "regex", `Regex L = new("x"u8);`, "line 1: UTF-8 string literals are not read"},
		{"a UTF-8 verbatim pattern", "regex", `Regex L = new(@"x"U8);`, "line 1: UTF-8 string literals are not read"},
		{"an enum value that is a string", "enum", `enum L { A = "1", B }`, "line 1: an enum value is not a number"},
		{"an enum value that is a hex sum", "enum", `enum L { A = 0xE+1 }`, "line 1: an enum value is not a number"},
		{"enum members with no comma", "enum", "enum L\n{\n    A\n    B\n}", "line 4: the text after an enum member is not read"},
		{"an enum with a base type", "enum", `enum L : int { A }`, "line 1: declared in a form that is not read"},
		{"an auto-property", "regex", `private static Regex L { get; } = new(@"x");`, "line 1: declared in a form that is not read"},
		{"a field with no initializer", "regex", `private static readonly Regex L;`, "line 1: declared in a form that is not read"},
		{"an auto-property beside a same-named helper field", "regex", "private static Regex L { get; } = new(@\"x\");\nclass Helper { private static readonly Regex L = new(@\"y\"); }", "line 1: declared in a form that is not read"},
		{"a verbatim string.Empty", "replace", `RegexReplace L = new(@"x", @string.Empty);`, "line 1: the replacement is not a literal"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := extract(c.src, "L", c.kind)
			if err == nil || err.Error() != c.want {
				t.Errorf("got %+v, %v; want %q", s, err, c.want)
			}
		})
	}
}

// TestExtractSymbolRefusesConditionalCompilation: a conditional directive
// anywhere in the file refuses it, since a branch can change the declaration,
// its class or the type a using alias binds.
func TestExtractSymbolRefusesConditionalCompilation(t *testing.T) {
	const decl = "private static readonly Regex L = new(@\"x\");\n"
	for _, c := range []struct{ name, src string }{
		{"an unrelated helper", decl + "#if DEBUG\nstatic void Log() { }\n#endif\n"},
		{"a conditional class header", "#if V5\npublic static class Parser\n#else\npublic static class ParserV4\n#endif\n{\n" + decl + "}\n"},
		{"a conditional using alias", "#if X\nusing Regex = Other.Regex;\n#endif\n" + decl},
		{"an #endif a comment hides", "#if FALSE\n/*\n#endif\n" + decl + "// */\n"},
		{"a form feed after the #", "#\fif X\n" + decl + "#endif\n"},
		{"a directive inside generic arguments", "private static readonly HashSet<\n#if X\nstring\n#endif\n> L = new() { \".mkv\" };"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := extractIn("class P\n{\n"+c.src+"}\n", regexIn("P"))
			if err == nil || !strings.HasSuffix(err.Error(), ": conditional compilation is not read") || !strings.HasPrefix(err.Error(), "line ") {
				t.Errorf("got %v, want a conditional compilation refusal", err)
			}
		})
	}
}

// TestExtractSymbolReads covers the token forms the reader joins itself:
// a constructed generic type, verbatim names, a directive between a type's
// tokens, and RegexOptions.None.
func TestExtractSymbolReads(t *testing.T) {
	t.Run("a constructed HashSet", func(t *testing.T) {
		s, err := extract(`HashSet<string> L = new HashSet<string>() { ".mkv" };`, "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a constructed Dictionary of the declared value type", func(t *testing.T) {
		s, err := extract(`Dictionary<string, Quality> L = new Dictionary<string, Quality>(StringComparer.Ordinal) { { ".mkv", Quality.Unknown } };`, "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a verbatim symbol name", func(t *testing.T) {
		s, err := extract(`Regex @L = new(@"x");`, "L", "regex")
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a region between a type's tokens", func(t *testing.T) {
		s, err := extract("HashSet<\n#region R\nstring\n#endregion\n> L = new() { \".mkv\" };", "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("RegexOptions.None alone is no option", func(t *testing.T) {
		s, err := extract(`Regex L = new(@"x", RegexOptions.None);`, "L", "regex")
		if err != nil || !slices.Equal(s.options, []string{"None"}) {
			t.Fatalf("got %+v, %v", s, err)
		}
		if opts, r := checkOptions("x", nil, s.options); r != nil || opts != (netregex.Options{}) {
			t.Errorf("options %+v, %+v; want none", opts, r)
		}
	})
	for name, src := range map[string]string{"qualified": `Other.Regex L = new(@"x");`, "nullable": `static readonly Regex? L = new(@"x");`, "an array": `static readonly Regex[] L = { new(@"x") };`} {
		t.Run("another type: "+name, func(t *testing.T) {
			if _, err := extract(src, "L", "regex"); !errors.Is(err, errRenamed) {
				t.Errorf("got %v, want renamed or removed", err)
			}
		})
	}
	t.Run("a method whose return type is qualified through record keeps its body closed", func(t *testing.T) {
		s, err := extract("static readonly Regex L = new(@\"x\");\nstatic record.Result M() { Regex L = new(@\"y\"); return null; }", "L", "regex")
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a type argument of the symbol's name in another field's initializer is no declaration", func(t *testing.T) {
		src := "class L { }\nclass P\n{\n    static object Other = new Dictionary<string, global::L>();\n    static readonly Regex L = new(@\"x\");\n}\n"
		s, err := extractIn(src, regexIn("P"))
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("an assignment inside another field's initializer is no declaration", func(t *testing.T) {
		s, err := extract("static Regex L = new(@\"x\");\nstatic readonly Regex Other = Pick(L = new(@\"y\"));\nstatic Regex Pick(Regex r) => r;", "L", "regex")
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a local of the same name in a method is no declaration", func(t *testing.T) {
		s, err := extract("static readonly Regex L = new(@\"x\");\nstatic void M() { Regex L = new(@\"y\"); }", "L", "regex")
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a long generic run and deep nesting", func(t *testing.T) {
		long := strings.Repeat("a < ", 1<<16) + strings.Repeat("(", 1<<16) + strings.Repeat(")", 1<<16) + ";\nRegex L = new(@\"x\");"
		s, err := extract(long, "L", "regex")
		if err != nil || s.pattern != "x" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
}

// TestExtractSymbolRefusesAliases: a using alias of a name the reader
// interprets gives that name another meaning, so it refuses the file.
func TestExtractSymbolRefusesAliases(t *testing.T) {
	for _, alias := range []string{"using RegexOptions = Other.Options;", "global using RegexOptions = Other.Options;", "global using unsafe RegexOptions = Other.Options;"} {
		t.Run(alias, func(t *testing.T) {
			src := alias + "\nclass P { static readonly Regex L = new(@\"x\", RegexOptions.IgnoreCase); }\n"
			_, err := extractIn(src, regexIn("P"))
			if want := "line 1: a using alias of a name the reader interprets"; err == nil || err.Error() != want {
				t.Errorf("got %v, want %q", err, want)
			}
		})
	}
}

// TestExtractSymbolReadsOnlyItsOwner: the declaration read is the one its
// owner, the namespace and type path the manifest names, declares; the same
// name anywhere else is never read in its place.
func TestExtractSymbolReadsOnlyItsOwner(t *testing.T) {
	const primary = "        static readonly Regex L = new(@\"primary\");\n"
	const helper = "        class Helper { static readonly Regex L = new(@\"helper\"); }\n"
	const using = "using System.Text.RegularExpressions;\n"
	parser := func(members string) string {
		return using + "namespace N\n{\n    class Parser\n    {\n" + members + "    }\n}\n"
	}
	for _, c := range []struct{ name, src, owner, want string }{
		{"a visible nested helper beside the field", parser(helper + primary), "N.Parser", "primary"},
		{"a file-scoped namespace", using + "namespace N;\nclass Parser\n{\n" + primary + "}\n", "N.Parser", "primary"},
		{"a record before its name", using + "namespace N { record Parser(int X)\n{\n" + primary + "} }\n", "N.Parser", "primary"},
		{"a constructor of a type named record", using + "class @record\n{\n    public record() { }\n" + primary + "}\n", "record", "primary"},
		{"a type with type parameters", using + "class Parser<T>\n{\n" + primary + "}\n", "Parser`1", "primary"},
		{"a block bodied == before the field", parser("        public static bool operator ==(Parser a, Parser b) { return true; }\n        public static bool operator !=(Parser a, Parser b) { return false; }\n" + primary + helper), "N.Parser", "primary"},
		{"a block bodied >= before the field", parser("        public static bool operator >=(Parser a, Parser b) { return true; }\n        public static bool operator <=(Parser a, Parser b) { return false; }\n" + primary + helper), "N.Parser", "primary"},
		{"a compound assignment operator before the field", parser("        public void operator +=(Parser b) { }\n" + primary + helper), "N.Parser", "primary"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := extractIn(c.src, regexIn(c.owner))
			if err != nil || s.pattern != c.want {
				t.Errorf("got %+v, %v; want %q", s, err, c.want)
			}
		})
	}
	for _, c := range []struct{ name, src string }{
		{"a sole nested helper", parser(helper)},
		{"another top-level type", using + "namespace N\n{\n    class Parser { }\n    class Other\n    {\n" + primary + "    }\n}\n"},
		{"a field moved to another file, its name left on an enum member and a helper", parser("        enum Rule { L }\n" + helper)},
		{"the owner's namespace without its type", "namespace N\n{\n    class Other { }\n}\n"},
		{"a file-local type of the owner's name (C# 11), the real type in another file", using + "namespace N;\nfile static class Parser\n{\n" + primary + "}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if s, err := extractIn(c.src, regexIn("N.Parser")); !errors.Is(err, errRenamed) {
				t.Errorf("got %+v, %v; want renamed or removed", s, err)
			}
		})
	}
	t.Run("a top-level statement", func(t *testing.T) {
		_, err := extractIn("System.Console.WriteLine(\"setup\");\n"+using+"class P\n{\n"+primary+"}\n", regexIn("P"))
		if want := "line 1: a statement or member outside a type"; err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	})
}

// TestExtractSymbolReadsAnEnumOnlyFromItsOwner: an enum's owner is its
// namespace (global:: for none); a file-local enum of its name, or the same
// enum in another namespace, is never read in its place.
func TestExtractSymbolReadsAnEnumOnlyFromItsOwner(t *testing.T) {
	enum := func(owner string) symbolDecl {
		return symbolDecl{Symbol: "QualitySource", Kind: kindEnum, Owner: owner}
	}
	for _, c := range []struct {
		name, src, owner string
		want             int // members read, 0 for renamed or removed
	}{
		{"in its namespace", "namespace N.Q\n{\n    public enum QualitySource { Unknown, Online }\n}\n", "N.Q", 2},
		{"in the global namespace", "public enum QualitySource { Unknown, Online }\n", globalOwner, 2},
		{"in another namespace for a global target", "namespace N.Q\n{\n    public enum QualitySource { Unknown, Online }\n}\n", globalOwner, 0},
		{"file-local in its namespace, the real one in another file", "namespace N.Q;\nfile enum QualitySource { Unknown, Online = 9 }\n", "N.Q", 0},
		{"file-local in the global namespace, the real one in another file", "file enum QualitySource { Unknown, Online = 9 }\n", globalOwner, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := extractIn(c.src, enum(c.owner))
			switch {
			case c.want == 0 && !errors.Is(err, errRenamed):
				t.Errorf("got %+v, %v; want renamed or removed", s, err)
			case c.want > 0 && (err != nil || len(s.members) != c.want):
				t.Errorf("got %+v, %v; want %d members", s, err, c.want)
			}
		})
	}
}

// TestManifestOwners: every symbol names its owner, global:: for the global
// namespace, and a refusal names the symbol with it as C# writes it.
func TestManifestOwners(t *testing.T) {
	m := &manifest{Upstreams: map[string]upstreamDecl{"sonarr": {}}}
	for _, c := range []struct{ name, owner, want string }{
		{"a namespace and type", "N.Parser", ""},
		{"the global namespace", globalOwner, ""},
		{"none", "", "e: no owner"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := m.validateSymbol(&symbolDecl{ID: "e", Upstream: "sonarr", Path: "src/E.cs", Owner: c.owner, Symbol: "E", Kind: kindEnum}, map[string]bool{})
			if got := fmt.Sprint(err); c.want == "" && err != nil || c.want != "" && got != c.want {
				t.Errorf("validateSymbol = %v, want %q", err, c.want)
			}
		})
	}
	for owner, want := range map[string]string{"N.Parser": "N.Parser.E", globalOwner: "global::E"} {
		if got := (&symbolDecl{Owner: owner, Symbol: "E"}).qualified(); got != want {
			t.Errorf("qualified(%q) = %q, want %q", owner, got, want)
		}
	}
}
