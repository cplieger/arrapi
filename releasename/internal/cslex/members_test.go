package cslex

import (
	"slices"
	"strings"
	"testing"
)

// member is a member's owner, type count and head text (tokens joined by
// spaces), the parts most rows check.
type member struct {
	owner, head string
	types       int
}

func members(t *testing.T, src string) ([]member, []Token) {
	t.Helper()
	code := codeOf(t, src)
	ms, err := Members(code)
	if err != nil {
		t.Fatalf("Members(%q): %v", src, err)
	}
	out := make([]member, len(ms))
	for i, m := range ms {
		texts := make([]string, 0, m.End-m.Head)
		for _, x := range code[m.Head:m.End] {
			texts = append(texts, x.Text)
		}
		out[i] = member{owner: m.Owner, head: strings.Join(texts, " "), types: m.Types}
	}
	return out, code
}

func codeOf(t *testing.T, src string) []Token {
	t.Helper()
	s, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex(%q): %v", src, err)
	}
	code, err := s.Code()
	if err != nil {
		t.Fatalf("Code(%q): %v", src, err)
	}
	return code
}

// TestMembers reads compiling C# files: each member's owner path, type count
// and head, in source order.
func TestMembers(t *testing.T) {
	for _, c := range []struct {
		name, src string
		want      []member
	}{
		{"a block namespace, a type and its members", "using System;\nnamespace A.B\n{\n    public class C\n    {\n        static int F = 1;\n        void M() { int x = 2; }\n    }\n}\n", []member{
			{"", "using System", 0}, {"", "namespace A . B", 0}, {"A.B", "public class C", 0}, {"A.B.C", "static int F = 1", 1}, {"A.B.C", "void M ( )", 1},
		}},
		{"a file-scoped namespace owns what follows it", "namespace A;\ninternal static class C { static int F = 1; }\n", []member{
			{"", "namespace A", 0}, {"A", "internal static class C", 0}, {"A.C", "static int F = 1", 1},
		}},
		{"a nested type and an enum at namespace scope", "namespace N { enum E { X, Y } class C { class D { int F = 1; } int G = 2; } }", []member{
			{"", "namespace N", 0}, {"N", "enum E", 0}, {"N", "class C", 0}, {"N.C", "class D", 1}, {"N.C.D", "int F = 1", 2}, {"N.C", "int G = 2", 1},
		}},
		{"a type's parameter count is part of its name", "class Box<T, U> where T : class { int F = 1; }", []member{
			{"", "class Box < T , U > where T : class", 0}, {"Box`2", "int F = 1", 1},
		}},
		{"a record before a name opens a type", "record R(int X) { int F = 1; } record class S { int G = 2; }", []member{
			{"", "record R ( int X )", 0}, {"R", "int F = 1", 1}, {"", "record class S", 0}, {"S", "int G = 2", 1},
		}},
		{"a record after a modifier and before ( is a constructor of a type named record", "class @record { public record() { int F = 1; } int G = 2; }", []member{
			{"", "class record", 0}, {"record", "public record ( )", 1}, {"record", "int G = 2", 1},
		}},
		{"block bodied operators end at their blocks", "class Q\n{\n    public static bool operator ==(Q a, Q b) { return true; }\n    public static bool operator !=(Q a, Q b) { return false; }\n    public static bool operator >=(Q a, Q b) { return false; }\n    public static bool operator <=(Q a, Q b) { return false; }\n    public void operator +=(Q b) { }\n    static readonly int F = 1;\n}\n", []member{
			{"", "class Q", 0},
			{"Q", "public static bool operator = = ( Q a , Q b )", 1},
			{"Q", "public static bool operator ! = ( Q a , Q b )", 1},
			{"Q", "public static bool operator > = ( Q a , Q b )", 1},
			{"Q", "public static bool operator < = ( Q a , Q b )", 1},
			{"Q", "public void operator + = ( Q b )", 1},
			{"Q", "static readonly int F = 1", 1},
		}},
		{"an initializer block runs to its ;, an expression body to its ;", "class C\n{\n    static int[] A = new[] { 1, 2 };\n    static System.Func<int> L = () => { return 1; };\n    static int P => A.Length;\n    int Q { get; set; }\n    int R;\n}\n", []member{
			{"", "class C", 0}, {"C", "static int [ ] A = new [ ]", 1}, {"C", "static System . Func < int > L = ( )", 1}, {"C", "static int P", 1}, {"C", "int Q", 1}, {"C", "int R", 1},
		}},
		{"attribute lists stay out of the head", "[assembly: X]\nnamespace N { [Fixture] class C { [Test, Category(\"a\")] void M() { } } }", []member{
			{"", "namespace N", 0}, {"N", "class C", 0}, {"N.C", "void M ( )", 1},
		}},
		{"a delegate and a global using outside every type", "global using static System.Math;\ndelegate int D(int x);\nclass C { }", []member{
			{"", "global using static System . Math", 0}, {"", "delegate int D ( int x )", 0}, {"", "class C", 0},
		}},
		{"a semicolon after a type body is an empty member", "class C { };\n", []member{
			{"", "class C", 0}, {"", "", 0},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := members(t, c.src)
			if !slices.Equal(got, c.want) {
				t.Errorf("Members:\n got %+v\nwant %+v", got, c.want)
			}
		})
	}
}

// TestMembersNext: Next is the first token after a member, or the first of
// the body a namespace or type opens.
func TestMembersNext(t *testing.T) {
	code := codeOf(t, "class C { int[] A = { 1 }; void M() { } int P => 1; int F; }")
	ms, err := Members(code)
	if err != nil {
		t.Fatal(err)
	}
	var next []string
	for _, m := range ms {
		next = append(next, code[m.Next].Text)
	}
	if want := []string{"int", "void", "int", "int", "}"}; !slices.Equal(next, want) {
		t.Errorf("tokens at Next %q, want %q", next, want)
	}
}

// TestMembersRefuses: a file the walk cannot read whole is refused at a
// line, with fixed words.
func TestMembersRefuses(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"a top-level statement", "System.Console.WriteLine(\"setup\");\nclass C { }", "line 1: a statement or member outside a type"},
		{"a top-level local function with a test attribute", "[TestCase(\"a\")]\nvoid M(string s) { }\n", "line 2: a statement or member outside a type"},
		{"a field outside every type", "namespace N { int F = 1; }", "line 1: a statement or member outside a type"},
		{"a member with no terminator", "class C\n{\n    int F\n}", "line 3: a member with no end"},
		{"attributes with no member after them", "class C\n{\n    [Test]\n}", "line 4: attributes with no member after them"},
		{"a } that closes no block", "class C { }\n}", "line 2: a } that closes no block"},
		{"an unterminated block", "class C {\n void M() { }", "line 2: an unterminated block"},
		{"an unterminated initializer", "class C { int[] A = { 1 }", "line 1: an unterminated expression"},
		{"a head that closes more than it opens", "class C { int F = 1); }", "line 1: a member's head closes more than it opens"},
		{"a file-scoped namespace inside another", "namespace A { namespace B; }", "line 1: a file-scoped namespace inside another namespace"},
		{"two file-scoped namespaces", "namespace A;\nnamespace B;\n", "line 2: a file-scoped namespace inside another namespace"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Members(codeOf(t, c.src))
			if err == nil || err.Error() != c.want {
				t.Errorf("Members = %v, want %q", err, c.want)
			}
		})
	}
}

// TestAssignment: an = assigns only when no operator character is joined to
// it before and no = or > after, which is how C# reads ==, !=, <=, >=, =>,
// ??= and the compound and shift assignments.
func TestAssignment(t *testing.T) {
	for _, c := range []struct {
		src  string
		at   int
		want bool
	}{
		{"x = 1", 1, true}, {"x=1", 1, true}, {"Name = \"a\"", 1, true}, {"} = new()", 1, true},
		{"a == b", 1, false}, {"a == b", 2, false}, {"a != b", 2, false}, {"a <= b", 2, false}, {"a >= b", 2, false},
		{"x => 1", 1, false}, {"a ??= b", 3, false}, {"a += b", 2, false}, {"a -= b", 2, false}, {"a *= b", 2, false},
		{"a /= b", 2, false}, {"a %= b", 2, false}, {"a &= b", 2, false}, {"a |= b", 2, false}, {"a ^= b", 2, false},
		{"a <<= b", 3, false}, {"a >>= b", 3, false}, {"a >>>= b", 4, false},
		{"a > = b", 2, true}, {"a = = b", 1, true}, {"x", 0, false},
	} {
		code := codeOf(t, c.src)
		if got := Assignment(code, c.at); got != c.want {
			t.Errorf("Assignment(%q, %d) = %v, want %v", c.src, c.at, got, c.want)
		}
	}
}

// TestModifier: every modifier a member or type head opens with, never a
// verbatim name.
func TestModifier(t *testing.T) {
	for _, m := range modifiers {
		if code := codeOf(t, m+" @"+m); !Modifier(code[0]) || Modifier(code[1]) {
			t.Errorf("%s: Modifier %v, @%s %v", m, Modifier(code[0]), m, Modifier(code[1]))
		}
	}
	if code := codeOf(t, "class"); Modifier(code[0]) {
		t.Error("class read as a modifier")
	}
}
