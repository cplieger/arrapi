package main

import (
	"slices"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

// csMember is one member of a C# file at member scope: toks[attrs:head] are
// its attribute lists, toks[head:end] its head, and toks[end] the token that
// ends the head: a {, a ;, the = of an =>, a } that closes its scope, or the
// end of the file. scope names the namespace and type bodies that hold it,
// "" being the file, so partial declarations of one type share it.
type csMember struct {
	scope            string
	attrs, head, end int
}

var (
	// scopeKeywords open a body of members.
	scopeKeywords = []string{"namespace", "class", "struct", "interface", "record"}
	// modifiers are every modifier a member's or a type's head can open with.
	modifiers = []string{"public", "private", "internal", "protected", "static", "readonly", "new", "const", "volatile", "unsafe", "async", "virtual", "override", "sealed", "abstract", "extern", "partial", "file", "ref", "required"}
)

func isModifier(t cslex.Token) bool { return slices.ContainsFunc(modifiers, t.Keyword) }

// walkMembers calls visit for each member at member scope, in source order,
// with pos at the member's end. visit returns read when it moved past the
// member's body itself; otherwise visit leaves pos at the end, and the walk
// moves past the body or initializer, or into a namespace or type body.
func (r *tokReader) walkMembers(visit func(csMember) (read bool, err error)) error {
	stack := []string{""}
	for r.pos < len(r.toks) {
		if t := r.peek(); t.Is(cslex.Punct, "}") {
			if len(stack) == 1 {
				return fail(t, "a } that closes no block")
			}
			stack, r.pos = stack[:len(stack)-1], r.pos+1
			continue
		}
		m, err := r.member(stack[len(stack)-1])
		if err != nil {
			return err
		}
		read, err := visit(m)
		switch head := r.toks[m.head:m.end]; {
		case err != nil:
			return err
		case read:
		case r.peek().Is(cslex.Punct, "{") && opensScope(head):
			r.pos++
			stack = append(stack, m.scope+"."+scopeName(head))
		default:
			if err := r.skipRest(assigns(head)); err != nil {
				return err
			}
		}
	}
	if len(stack) > 1 {
		return fail(r.peek(), "an unterminated block")
	}
	return nil
}

// member moves past the attribute lists and the head of the member at pos,
// in scope.
func (r *tokReader) member(scope string) (csMember, error) {
	m := csMember{attrs: r.pos, scope: scope}
	for r.peek().Is(cslex.Punct, "[") {
		r.pos++
		if _, err := r.until("]"); err != nil {
			return m, err
		}
	}
	m.head = r.pos
	err := r.head()
	m.end = r.pos
	return m, err
}

// head moves to the token that ends a member's head at depth 0.
func (r *tokReader) head() error {
	depth := 0
	for r.pos < len(r.toks) {
		t := r.toks[r.pos]
		switch {
		case depth == 0 && (t.Is(cslex.Punct, "{") || t.Is(cslex.Punct, ";") || t.Is(cslex.Punct, "}") || r.arrow()):
			return nil
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
		if depth < 0 {
			return fail(t, "a member's head closes more than it opens")
		}
		r.pos++
	}
	return nil
}

func opener(t cslex.Token) bool {
	return t.Kind == cslex.Punct && t.Text != "" && strings.IndexByte("([{", t.Text[0]) >= 0
}

func closer(t cslex.Token) bool {
	return t.Kind == cslex.Punct && t.Text != "" && strings.IndexByte(")]}", t.Text[0]) >= 0
}

// arrow reports whether the tokens at pos are =>, written as one.
func (r *tokReader) arrow() bool {
	return r.pos+1 < len(r.toks) && r.toks[r.pos].Is(cslex.Punct, "=") && r.toks[r.pos+1].Is(cslex.Punct, ">") && r.toks[r.pos+1].Start == r.toks[r.pos].End
}

// assignment reports whether toks opens with = written apart from a next =
// or >, which would make it == or =>.
func assignment(toks []cslex.Token) bool {
	if len(toks) == 0 || !toks[0].Is(cslex.Punct, "=") {
		return false
	}
	return len(toks) == 1 || toks[1].Start != toks[0].End || !toks[1].Is(cslex.Punct, "=") && !toks[1].Is(cslex.Punct, ">")
}

// opensScope reports whether head is modifiers, then a keyword that opens a
// body of members (record only before a name or class or struct).
func opensScope(head []cslex.Token) bool {
	return scopeKeyword(head) >= 0
}

// scopeKeyword is the index of the keyword opening head's body of members,
// after its modifiers, or -1.
func scopeKeyword(head []cslex.Token) int {
	for i, t := range head {
		switch {
		case t.Keyword("record") && (i+1 == len(head) || head[i+1].Is(cslex.Punct, ".")):
			return -1
		case slices.ContainsFunc(scopeKeywords, t.Keyword):
			return i
		case !isModifier(t):
			return -1
		}
	}
	return -1
}

// scopeName is the name a scope head declares: a namespace's dotted name, a
// type's name.
func scopeName(head []cslex.Token) string {
	i := scopeKeyword(head) + 1
	for i < len(head) && (head[i].Keyword("class") || head[i].Keyword("struct")) {
		i++
	}
	var b strings.Builder
	for ; i < len(head) && (head[i].Kind == cslex.Ident || head[i].Is(cslex.Punct, ".")); i++ {
		b.WriteString(head[i].Text)
	}
	return b.String()
}

// skipRest moves past a member's body or initializer: a ;, a { block (with,
// in an initializer, what follows it to the ;), or an => expression to its
// ;.
func (r *tokReader) skipRest(initializer bool) error {
	switch t := r.peek(); {
	case t.Is(cslex.Punct, ";"):
		r.pos++
	case t.Is(cslex.Punct, "{"):
		r.pos++
		if _, err := r.until("}"); err != nil || !initializer {
			return err
		}
		_, err := r.until(";")
		return err
	case r.arrow():
		r.pos += 2
		_, err := r.until(";")
		return err
	}
	return nil
}

// until returns the tokens from pos to end, the closer of the delimiter open
// before pos (or the ; of an expression), at depth 0 of (, [ and {, and
// moves past it.
func (r *tokReader) until(end string) ([]cslex.Token, error) {
	start, depth := r.pos, 0
	for t := r.next(); t.Kind != 0; t = r.next() {
		switch {
		case depth == 0 && t.Is(cslex.Punct, end):
			return r.toks[start : r.pos-1], nil
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return nil, fail(r.peek(), "an unterminated "+map[string]string{")": "argument list", "]": "attribute list", "}": "block", ";": "expression"}[end])
}

// split cuts toks at the commas at depth 0 of (, [ and {; no tokens is no
// group.
func split(toks []cslex.Token) [][]cslex.Token {
	if len(toks) == 0 {
		return nil
	}
	var out [][]cslex.Token
	start, depth := 0, 0
	for i, t := range toks {
		switch {
		case depth == 0 && t.Is(cslex.Punct, ","):
			out, start = append(out, toks[start:i]), i+1
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return append(out, toks[start:])
}

// assigns reports whether head holds an = at depth 0: a field's or a
// variable's initializer.
func assigns(head []cslex.Token) bool { return assignAt(head) < len(head) }

// assignAt is the index of head's first = at depth 0, or len(head).
func assignAt(head []cslex.Token) int {
	depth := 0
	for i, t := range head {
		switch {
		case depth == 0 && assignment(head[i:]):
			return i
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return len(head)
}

// mentions returns the indexes at which head names symbol in its
// declaration part: anywhere before its first = at depth 0, and after it as
// another declarator (", name ="). Any such mention is a declaration
// candidate, so no form the reader does not parse can hide one.
func mentions(head []cslex.Token, symbol string) []int {
	var out []int
	eq := assignAt(head)
	for i, t := range head {
		after := i > eq && i > 0 && head[i-1].Is(cslex.Punct, ",") && assignment(head[i+1:])
		if t.Is(cslex.Ident, symbol) && (i < eq || after) {
			out = append(out, i)
		}
	}
	return out
}

// single reports whether a field head declares one variable: no comma at
// depth 0 of brackets and angle brackets before its =, and no ", name =" at
// depth 0 after it.
func single(head []cslex.Token) bool {
	eq := assignAt(head)
	depth := 0
	for i, t := range head {
		switch {
		case opener(t) || i < eq && t.Is(cslex.Punct, "<"):
			depth++
		case closer(t) || i < eq && t.Is(cslex.Punct, ">"):
			depth--
		case depth == 0 && t.Is(cslex.Punct, ",") && (i < eq || i+2 < len(head) && head[i+1].Kind == cslex.Ident && assignment(head[i+2:])):
			return false
		}
	}
	return true
}

// parameterList is the index of the ( that opens a method head's
// parameters: the first at depth 0, before any =, after a name that is no
// modifier or after a name's type parameters; -1 when head has none.
func parameterList(head []cslex.Token) int {
	depth := 0
	for i, t := range head[:assignAt(head)] {
		switch {
		case depth == 0 && t.Is(cslex.Punct, "(") && i > 0 && (head[i-1].Is(cslex.Punct, ">") || head[i-1].Kind == cslex.Ident && !isModifier(head[i-1])):
			return i
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return -1
}
