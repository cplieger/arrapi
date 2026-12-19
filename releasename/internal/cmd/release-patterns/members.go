package main

import (
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

func opener(t cslex.Token) bool {
	return t.Kind == cslex.Punct && t.Text != "" && strings.IndexByte("([{", t.Text[0]) >= 0
}

func closer(t cslex.Token) bool {
	return t.Kind == cslex.Punct && t.Text != "" && strings.IndexByte(")]}", t.Text[0]) >= 0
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

// assignAt is the index of head's first assignment = at depth 0, or
// len(head); code is head and what follows it.
func assignAt(head, code []cslex.Token) int {
	depth := 0
	for i, t := range head {
		switch {
		case depth == 0 && cslex.Assignment(code, i):
			return i
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return len(head)
}

// parameterList is the index of the ( that opens a method head's
// parameters: the first at depth 0, past the leading modifiers and before
// any =, after a name or a name's type parameters; -1 when head has none.
func parameterList(head, code []cslex.Token) int {
	start := 0
	for start < len(head) && cslex.Modifier(head[start]) {
		start++
	}
	depth, end := 0, assignAt(head, code)
	for i := start; i < end; i++ {
		switch t := head[i]; {
		case depth == 0 && t.Is(cslex.Punct, "(") && i > start && (head[i-1].Is(cslex.Punct, ">") || head[i-1].Kind == cslex.Ident):
			return i
		case opener(t):
			depth++
		case closer(t):
			depth--
		}
	}
	return -1
}
