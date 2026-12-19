package cslex

import (
	"slices"
	"strconv"
	"strings"
)

// Member is one member of a C# file outside every method body: a using
// directive, a namespace, a type, an enum, a delegate, a field, a method, a
// property, an indexer, an event or an operator. In the code Members read,
// [Attrs:Head) are its attribute lists, [Head:End) its head, and End the
// token that ends the head: a {, a ;, or the = of an =>. Next is the first
// token after the member: past its ;, its block, its initializer to its ;,
// or its => expression to its ;, or, for a namespace or type, the first
// token of its body. Owner is the dotted path of the namespaces and types
// that hold the member, "" for none; a type with type parameters carries
// their count (Box`1). Types counts the types in that path.
type Member struct {
	Owner                         string
	Attrs, Head, End, Next, Types int
}

var (
	scopeKeywords = []string{"namespace", "class", "struct", "interface", "record"}
	modifiers     = []string{"public", "private", "internal", "protected", "static", "readonly", "new", "const", "volatile", "unsafe", "async", "virtual", "override", "sealed", "abstract", "extern", "partial", "file", "ref", "required"}
)

// Modifier reports whether t is a modifier a member's or a type's head can
// open with.
func Modifier(t Token) bool { return slices.ContainsFunc(modifiers, t.Keyword) }

// Assignment reports whether code[i] is an = that assigns: joined neither to
// an operator character before it (==, !=, <=, >=, ??= or a compound
// assignment) nor to an = or > after it (==, =>).
func Assignment(code []Token, i int) bool {
	if i < 0 || i >= len(code) || !code[i].Is(Punct, "=") {
		return false
	}
	t := code[i]
	if i > 0 && code[i-1].End == t.Start && oneOf(code[i-1], "<>!=+-*/%&|^?") {
		return false
	}
	return i+1 == len(code) || code[i+1].Start != t.End || !code[i+1].Is(Punct, "=") && !code[i+1].Is(Punct, ">")
}

// Members reads code's members in source order. It refuses a block that does
// not close, a } that closes none, a head that runs to a } or to the end of
// the file, and a member outside every type other than a using directive, a
// namespace, a type, an enum or a delegate. A file-scoped namespace owns
// every member after it.
func Members(code []Token) ([]Member, error) {
	w := &walk{code: code}
	frames := []Member{{}}
	var out []Member
	for w.pos < len(code) {
		in := frames[len(frames)-1]
		if t := code[w.pos]; t.Is(Punct, "}") {
			if len(frames) == 1 {
				return nil, w.fail(t, "a } that closes no block")
			}
			frames, w.pos = frames[:len(frames)-1], w.pos+1
			continue
		}
		m, err := w.member(in)
		if err != nil {
			return nil, err
		}
		head := code[m.Head:m.End]
		scope := scopeKeyword(head)
		if err := w.check(m, head, scope); err != nil {
			return nil, err
		}
		switch end := code[m.End]; {
		case scope >= 0 && head[scope].Keyword("namespace") && end.Is(Punct, ";"):
			if len(frames) > 1 || frames[0].Owner != "" {
				return nil, w.fail(head[0], "a file-scoped namespace inside another namespace")
			}
			frames[0].Owner = scopeName(head, scope)
			w.pos = m.End + 1
		case scope >= 0 && end.Is(Punct, "{"):
			w.pos = m.End + 1
			inner := Member{Owner: qualify(in.Owner, scopeName(head, scope)), Types: in.Types}
			if !head[scope].Keyword("namespace") {
				inner.Types++
			}
			frames = append(frames, inner)
		default:
			if err := w.rest(m.End, assigns(head, code[m.Head:])); err != nil {
				return nil, err
			}
		}
		m.Next = w.pos
		out = append(out, m)
	}
	if len(frames) > 1 {
		return nil, w.fail(Token{Line: code[len(code)-1].Line}, "an unterminated block")
	}
	return out, nil
}

// check refuses a member that runs to a } or to the end of the file, and a
// member outside every type that holds no members of its own.
func (w *walk) check(m Member, head []Token, scope int) error {
	if m.End == len(w.code) || w.code[m.End].Is(Punct, "}") {
		if len(head) == 0 {
			return w.fail(w.code[min(m.End, len(w.code)-1)], "attributes with no member after them")
		}
		return w.fail(head[0], "a member with no end")
	}
	if m.Types > 0 || len(head) == 0 || scope >= 0 || leading(head, "using") || leading(head, "enum") || leading(head, "delegate") {
		return nil
	}
	return w.fail(head[0], "a statement or member outside a type")
}

// leading reports whether head opens with word, after global for a using
// directive and after the modifiers otherwise.
func leading(head []Token, word string) bool {
	i := 0
	if word == "using" && len(head) > 0 && head[0].Keyword("global") {
		i = 1
	}
	for word != "using" && i < len(head) && Modifier(head[i]) {
		i++
	}
	return i < len(head) && head[i].Keyword(word)
}

func qualify(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "." + name
}

type walk struct {
	code []Token
	pos  int
}

func (w *walk) fail(t Token, what string) error { return &Error{Line: t.Line, What: what} }

// member moves past the attribute lists and the head at pos.
func (w *walk) member(in Member) (Member, error) {
	m := Member{Owner: in.Owner, Types: in.Types, Attrs: w.pos}
	for w.pos < len(w.code) && w.code[w.pos].Is(Punct, "[") {
		w.pos++
		if err := w.skip("]"); err != nil {
			return m, err
		}
	}
	m.Head = w.pos
	depth := 0
	for ; w.pos < len(w.code); w.pos++ {
		t := w.code[w.pos]
		switch {
		case depth == 0 && (t.Is(Punct, "{") || t.Is(Punct, ";") || t.Is(Punct, "}") || w.arrow(w.pos)):
			m.End = w.pos
			return m, nil
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
		if depth < 0 {
			return m, w.fail(t, "a member's head closes more than it opens")
		}
	}
	m.End = w.pos
	return m, nil
}

// rest moves past what follows a head that ends at end: its ;, its block (and
// for an initializer what follows the block to its ;), or its => expression
// to its ;.
func (w *walk) rest(end int, initializer bool) error {
	w.pos = end + 1
	switch t := w.code[end]; {
	case t.Is(Punct, "{"):
		if err := w.skip("}"); err != nil || !initializer {
			return err
		}
		return w.skip(";")
	case w.arrow(end):
		w.pos++
		return w.skip(";")
	}
	return nil
}

func (w *walk) arrow(i int) bool {
	return i+1 < len(w.code) && w.code[i].Is(Punct, "=") && w.code[i+1].Is(Punct, ">") && w.code[i+1].Start == w.code[i].End
}

// skip moves past the closer end of the delimiter open before pos (or the ;
// of an expression), at depth 0 of (, [ and {.
func (w *walk) skip(end string) error {
	for depth := 0; w.pos < len(w.code); {
		t := w.code[w.pos]
		w.pos++
		switch {
		case depth == 0 && t.Is(Punct, end):
			return nil
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return w.fail(Token{Line: w.code[len(w.code)-1].Line}, "an unterminated "+map[string]string{"]": "attribute list", "}": "block", ";": "expression"}[end])
}

func opener(t Token) bool { return oneOf(t, "([{") }

func closer(t Token) bool { return oneOf(t, ")]}") }

// oneOf reports whether t is one of the punctuation characters in set.
func oneOf(t Token, set string) bool {
	return t.Kind == Punct && len(t.Text) == 1 && strings.IndexByte(set, t.Text[0]) >= 0
}

// assigns reports whether head holds an assignment = at depth 0, which makes
// it a field's initializer; code is head and what follows it.
func assigns(head, code []Token) bool {
	depth := 0
	for i, t := range head {
		switch {
		case depth == 0 && Assignment(code, i):
			return true
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return false
}

// scopeKeyword is the index of the keyword after head's modifiers that opens
// a namespace or a type, or -1. It opens one only before a name (record also
// before class or struct).
func scopeKeyword(head []Token) int {
	i := 0
	for i < len(head) && Modifier(head[i]) {
		i++
	}
	if i+1 < len(head) && slices.ContainsFunc(scopeKeywords, head[i].Keyword) && head[i+1].Kind == Ident {
		return i
	}
	return -1
}

// scopeName is the name the head declares with its keyword at k: a
// namespace's dotted name, a type's name with its type parameter count.
func scopeName(head []Token, k int) string {
	i := k + 1
	if head[k].Keyword("record") && (head[i].Keyword("class") || head[i].Keyword("struct")) {
		i++
	}
	var b strings.Builder
	for ; i < len(head) && (head[i].Kind == Ident || head[i].Is(Punct, ".")); i++ {
		b.WriteString(head[i].Text)
	}
	if i < len(head) && head[i].Is(Punct, "<") {
		n, depth := 1, 0
		for i++; i < len(head) && (depth > 0 || !head[i].Is(Punct, ">")); i++ {
			switch {
			case opener(head[i]) || head[i].Is(Punct, "<"):
				depth++
			case closer(head[i]) || head[i].Is(Punct, ">"):
				depth--
			case depth == 0 && head[i].Is(Punct, ","):
				n++
			}
		}
		b.WriteString("`" + strconv.Itoa(n))
	}
	return b.String()
}
