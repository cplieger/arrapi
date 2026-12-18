package main

import (
	"errors"
	"slices"
	"testing"
)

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
		s, err := extractSymbol([]byte(src), "Quoted", "regex")
		if err != nil || s.pattern != `a"b\d` || !slices.Equal(s.options, []string{"IgnoreCase", "Compiled"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("regular string escapes", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Escaped", "regex")
		if err != nil || s.pattern != `c\dé` {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("replace with string.Empty", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Clean", "replace")
		if err != nil || s.pattern != `-x$` || s.replacement != "" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("replace with a literal", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Literal", "replace")
		if err != nil || s.replacement != "z" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a concatenated pattern is refused", func(t *testing.T) {
		if _, err := extractSymbol([]byte(src), "Joined", "regex"); err == nil {
			t.Errorf("no error")
		}
	})
	t.Run("hash set", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Set", "list")
		if err != nil || !slices.Equal(s.values, []string{".par2", ".nzb"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("dictionary keys", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Keys", "list")
		if err != nil || !slices.Equal(s.values, []string{".webm", ".m2ts"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("enum values count on", func(t *testing.T) {
		s, err := extractSymbol([]byte(src), "Source", "enum")
		want := []enumMember{{"UNKNOWN", 0}, {"CAM", 1}, {"DVD", 5}, {"TV", 6}}
		if err != nil || !slices.Equal(s.members, want) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	for _, name := range []string{"Commented", "Block"} {
		t.Run("a commented declaration is absent: "+name, func(t *testing.T) {
			if _, err := extractSymbol([]byte(src), name, "regex"); !errors.Is(err, errRenamed) {
				t.Errorf("got %v, want renamed or removed", err)
			}
		})
	}
	t.Run("a declaration of another type is absent", func(t *testing.T) {
		if _, err := extractSymbol([]byte(src), "Set", "regex"); !errors.Is(err, errRenamed) {
			t.Errorf("got %v, want renamed or removed", err)
		}
	})
	t.Run("raw string literals are refused", func(t *testing.T) {
		if _, err := extractSymbol([]byte(`Regex R = new("""x""");`), "R", "regex"); err == nil {
			t.Errorf("no error")
		}
	})
	t.Run("a comparer and a trailing comma", func(t *testing.T) {
		s, err := extractSymbol([]byte(`HashSet<string> L = new(StringComparer.OrdinalIgnoreCase) { ".mkv", ".avi", };`), "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv", ".avi"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a string that holds a brace is an entry", func(t *testing.T) {
		s, err := extractSymbol([]byte(`HashSet<string> L = new() { ".mkv", "}", ".avi" };`), "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv", "}", ".avi"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("a character past U+FFFF as its two UTF-16 halves", func(t *testing.T) {
		s, err := extractSymbol([]byte(`Regex L = new("a\uD83D\uDE00b");`), "L", "regex")
		if err != nil || s.pattern != "a\U0001F600b" {
			t.Errorf("got %+v, %v", s, err)
		}
	})
	t.Run("an interpolated string is one token, holes and all", func(t *testing.T) {
		src := `string M() => $"tt{id.Replace("tt", "").PadLeft(7, '0')}{{x}}{new[] { "}" }.Length}"; HashSet<string> L = new() { ".mkv" };`
		s, err := extractSymbol([]byte(src), "L", "list")
		if err != nil || !slices.Equal(s.values, []string{".mkv"}) {
			t.Errorf("got %+v, %v", s, err)
		}
	})
}

// TestExtractSymbolRefusesWhatItDoesNotRead: a declaration in a shape the
// reader does not model is refused, never read in part.
func TestExtractSymbolRefusesWhatItDoesNotRead(t *testing.T) {
	for _, c := range []struct{ name, kind, src, want string }{
		{"an entry that is a name", "list", `HashSet<string> L = new() { ".mkv", Other };`, `entry "Other" is not one string literal`},
		{"a concatenated entry", "list", `HashSet<string> L = new() { ".m" + "kv" };`, `"+" after entry ".m" is not read`},
		{"a collection argument", "list", `HashSet<string> L = new(Other) { ".mkv" };`, `constructor argument "Other" is not read`},
		{"an upper-case entry", "list", `HashSet<string> L = new() { ".MKV" };`, `entry ".MKV" is not lower case`},
		{"a dictionary entry that is no pair", "list", `Dictionary<string, Quality> L = new() { ".mkv" };`, `entry ".mkv" is not { key, value }`},
		{"a dictionary value that is no name", "list", `Dictionary<string, Quality> L = new() { { ".mkv", "x" } };`, `the value of entry ".mkv" is "x", not a name`},
		{"a dictionary value that is an expression", "list", `Dictionary<string, Quality> L = new() { { ".mkv", new Quality() } };`, `expected "}", got "Quality"`},
		{"another constructed type", "list", `HashSet<string> L = new List<string>() { ".mkv" };`, "constructs List<string>, not the declared HashSet<string>"},
		{"another constructed regex", "regex", `Regex L = new Other(@"x");`, "constructs Other, not the declared Regex"},
		{"a symbol declared twice", "list", `HashSet<string> L = new() { ".mkv" }; HashSet<string> L = new() { ".avi" };`, "declared more than once"},
		{"a call after the initializer", "list", `HashSet<string> L = new() { ".mkv" }.Concat(Other).ToHashSet();`, `expected ";", got ".Concat"`},
		{"a culture comparer", "list", `HashSet<string> L = new(StringComparer.CurrentCulture) { ".mkv" };`, `constructor argument "StringComparer.CurrentCulture" is not read`},
		{"a call after the constructor", "regex", `Regex L = new(@"x", RegexOptions.IgnoreCase).Something;`, `expected ";", got ".Something"`},
		{"options as two arguments", "regex", `Regex L = new(@"x", RegexOptions.IgnoreCase, RegexOptions.Compiled);`, `argument "," is not read`},
		{"an interpolated pattern", "regex", `Regex L = new($"x{y}");`, "the pattern is not one string literal"},
		{"half of a character", "regex", `Regex L = new("\uD83D");`, `escape \uD83D is half of a character`},
		{"conditional compilation", "list", "#if DEBUG\nHashSet<string> L = new() { \".mkv\" };\n#endif\n", "conditional compilation is not read"},
		{"an enum value that is a string", "enum", `enum L { A = "1", B }`, `enum value "1" is not a number`},
		{"enum members with no comma", "enum", `enum L { A B }`, `"B" after enum member "A" is not read`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := extractSymbol([]byte(c.src), "L", c.kind)
			if err == nil || err.Error() != c.want {
				t.Errorf("got %+v, %v; want %q", s, err, c.want)
			}
		})
	}
}
