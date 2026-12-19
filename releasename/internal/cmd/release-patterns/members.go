package main

import (
	"slices"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

// csMember is one member of a C# file at member scope: toks[attrs:head] are
// its attribute lists, toks[head:end] its head, and toks[end] the token that
// ends the head: a {, a ;, the = of an =>, a } that closes its scope, or the
// end of the file. scope numbers the namespace or type body that holds it,
// 0 being the file.
type csMember struct {
	attrs, head, end int
	scope            int
}

var (
	// scopeKeywords open a body of members; typeModifiers may come before.
	scopeKeywords = []string{"namespace", "class", "struct", "interface", "record"}
	typeModifiers = []string{"public", "private", "internal", "protected", "static", "sealed", "abstract", "partial", "file", "unsafe", "new", "readonly", "ref"}
)

// walkMembers calls visit for each member at member scope, in source order,
// with pos at the member's end. visit returns read when it moved past the
// member's body itself; otherwise visit leaves pos at the end, and the walk
// moves past the body or initializer, or into a namespace or type body.
func (r *tokReader) walkMembers(visit func(csMember) (read bool, err error)) error {
	stack, scopes := []int{0}, 1
	for r.pos < len(r.toks) {
		if t := r.peek(); t.Is(cslex.Punct, "}") {
			if len(stack) == 1 {
				return fail(t, "a } that closes no block")
			}
			stack, r.pos = stack[:len(stack)-1], r.pos+1
			continue
		}
		m := csMember{attrs: r.pos, scope: stack[len(stack)-1]}
		for r.peek().Is(cslex.Punct, "[") {
			r.pos++
			if _, err := r.until("]"); err != nil {
				return err
			}
		}
		m.head = r.pos
		if err := r.head(); err != nil {
			return err
		}
		m.end = r.pos
		read, err := visit(m)
		switch {
		case err != nil:
			return err
		case read:
		case r.peek().Is(cslex.Punct, "{") && opensScope(r.toks[m.head:m.end]):
			r.pos++
			stack, scopes = append(stack, scopes), scopes+1
		default:
			if err := r.skipRest(); err != nil {
				return err
			}
		}
	}
	if len(stack) > 1 {
		return fail(r.peek(), "an unterminated block")
	}
	return nil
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

func opener(t cslex.Token) bool { return t.Kind == cslex.Punct && strings.Contains("([{", t.Text) }

func closer(t cslex.Token) bool { return t.Kind == cslex.Punct && strings.Contains(")]}", t.Text) }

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
// body of members.
func opensScope(head []cslex.Token) bool {
	for _, t := range head {
		if slices.ContainsFunc(scopeKeywords, t.Keyword) {
			return true
		}
		if !slices.ContainsFunc(typeModifiers, t.Keyword) {
			return false
		}
	}
	return false
}

// skipRest moves past a member's body or initializer: a ;, a { block, or an
// => expression to its ;.
func (r *tokReader) skipRest() error {
	switch t := r.peek(); {
	case t.Is(cslex.Punct, ";"):
		r.pos++
	case t.Is(cslex.Punct, "{"):
		r.pos++
		_, err := r.until("}")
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

// declarators returns the indexes in head of the names it declares: each
// variable before a depth-0 = (the first, and one after each later depth-0
// comma); else a type's or an enum's name after its keyword; else the name
// before a method's parameter list; else a last name (a property or a field
// with no initializer).
func declarators(head []cslex.Token) []int {
	var out []int
	depth, assigned := 0, false
	for i, t := range head {
		switch {
		case depth == 0 && assignment(head[i:]) && i > 0 && head[i-1].Kind == cslex.Ident && (!assigned || i > 1 && head[i-2].Is(cslex.Punct, ",")):
			out, assigned = append(out, i-1), true
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	if assigned {
		return out
	}
	for i, t := range head {
		if i+1 < len(head) && (slices.ContainsFunc(scopeKeywords, t.Keyword) || t.Keyword("enum")) && head[i+1].Kind == cslex.Ident {
			return []int{i + 1}
		}
	}
	if i := slices.IndexFunc(head, func(t cslex.Token) bool { return t.Is(cslex.Punct, "(") }); i > 0 && head[i-1].Kind == cslex.Ident {
		return []int{i - 1}
	}
	if n := len(head); n > 1 && head[n-1].Kind == cslex.Ident {
		return []int{n - 1}
	}
	return nil
}
