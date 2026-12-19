package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

// csSymbol is one C# declaration's imported content.
type csSymbol struct {
	pattern     string
	options     []string
	replacement string
	values      []string
	members     []enumMember
}

type enumMember struct {
	name  string
	value int
}

// The manifest's symbol kinds.
const (
	kindRegex   = "regex"
	kindReplace = "replace"
	kindList    = "list"
	kindEnum    = "enum"
)

// declTypes are the C# types each manifest kind reads, one token a word: "*"
// is any one name, and string and enum are keywords.
var declTypes = map[string][]string{
	kindRegex:   {"Regex"},
	kindReplace: {"RegexReplace"},
	kindList:    {"HashSet < string >", "Dictionary < string , * >"},
	kindEnum:    {"enum"},
}

// extractSymbol reads symbol's declaration from a C# file. A symbol absent,
// or declared with another type, is "renamed or removed". A regex or list
// declaration ends at its semicolon, so nothing after it goes unread.
func extractSymbol(src []byte, symbol, kind string) (csSymbol, error) {
	s, err := cslex.Lex(src)
	if err != nil {
		return csSymbol{}, err
	}
	toks, err := s.Code()
	if err != nil {
		return csSymbol{}, err
	}
	d, err := findDecl(toks, symbol, kind)
	if err != nil {
		return csSymbol{}, err
	}
	r := &tokReader{toks: toks, pos: d.at}
	var sym csSymbol
	switch kind {
	case kindRegex, kindReplace:
		sym, err = r.regexDecl(kind, d.typ)
	case kindList:
		sym, err = r.listDecl(d.typ)
	default:
		return r.enumDecl()
	}
	if err == nil {
		err = r.expect(";")
	}
	if err != nil {
		return csSymbol{}, err
	}
	return sym, nil
}

var (
	errRenamed  = errors.New("renamed or removed")
	errDeclared = errors.New("declared more than once")
)

// decl is where a declaration is: typ is its type's text, first the index
// of the type's first token, at the index after its name.
type decl struct {
	typ       string
	first, at int
}

// findDecl finds symbol's one declaration: a name token that a type of kind
// precedes, then a field initializer's = (an enum: its {). Every such name
// is a candidate, whatever follows it, so a second one refuses the symbol
// instead of hiding behind a form that is not read.
func findDecl(toks []cslex.Token, symbol, kind string) (decl, error) {
	found := decl{at: -1}
	for i, t := range toks {
		if !t.Is(cslex.Ident, symbol) {
			continue
		}
		for _, typ := range declTypes[kind] {
			words := strings.Fields(typ)
			text, ok := matchType(toks, i-len(words), words)
			if !ok {
				continue
			}
			if found.at >= 0 {
				return decl{}, errDeclared
			}
			found = decl{typ: text, first: i - len(words), at: i + 1}
		}
	}
	if found.at < 0 {
		return decl{}, errRenamed
	}
	form := "="
	if kind == kindEnum {
		form = "{"
	}
	if found.at >= len(toks) || !toks[found.at].Is(cslex.Punct, form) {
		return decl{}, fail(toks[found.at-1], "declared in a form that is not read")
	}
	return found, nil
}

// matchType reports whether toks[at:] opens the type that words spell, not
// qualified by a name before it, with the type's text.
func matchType(toks []cslex.Token, at int, words []string) (string, bool) {
	if at < 0 || at+len(words) > len(toks) {
		return "", false
	}
	if at > 0 && (toks[at-1].Is(cslex.Punct, ".") || toks[at-1].Is(cslex.Punct, ":")) {
		return "", false
	}
	var b strings.Builder
	for i, w := range words {
		t := toks[at+i]
		var ok bool
		switch w {
		case "*":
			ok = t.Kind == cslex.Ident
		case "string", "enum":
			ok = t.Keyword(w)
		case "<", ">", ",":
			ok = t.Is(cslex.Punct, w)
		default:
			ok = t.Is(cslex.Ident, w)
		}
		if !ok {
			return "", false
		}
		b.WriteString(t.Text)
	}
	return b.String(), true
}

// fail is a refusal at t's line.
func fail(t cslex.Token, what string) error { return &cslex.Error{Line: t.Line, What: what} }

type tokReader struct {
	toks []cslex.Token
	pos  int
}

// peek returns the next token; past the last one it returns a token of no
// kind on the last line.
func (r *tokReader) peek() cslex.Token {
	if r.pos < len(r.toks) {
		return r.toks[r.pos]
	}
	var end cslex.Token
	if len(r.toks) > 0 {
		end.Line = r.toks[len(r.toks)-1].Line
	}
	return end
}

func (r *tokReader) next() cslex.Token {
	t := r.peek()
	if r.pos < len(r.toks) {
		r.pos++
	}
	return t
}

func (r *tokReader) expect(text string) error {
	if t := r.next(); !t.Is(cslex.Punct, text) {
		return fail(t, "expected "+strconv.Quote(text))
	}
	return nil
}

// name reads the qualified name Ident (. Ident)* that t starts, returning its
// parts; t is the one part when it is no identifier.
func (r *tokReader) name(t cslex.Token) []cslex.Token {
	parts := []cslex.Token{t}
	for t.Kind == cslex.Ident && r.pos+1 < len(r.toks) && r.toks[r.pos].Is(cslex.Punct, ".") && r.toks[r.pos+1].Kind == cslex.Ident {
		t = r.toks[r.pos+1]
		parts = append(parts, t)
		r.pos += 2
	}
	return parts
}

// isName reports whether parts are the two-part name first.second, first a
// keyword when keyword is set.
func isName(parts []cslex.Token, first, second string, keyword bool) bool {
	if len(parts) != 2 || !parts[1].Is(cslex.Ident, second) {
		return false
	}
	if keyword {
		return parts[0].Keyword(first)
	}
	return parts[0].Is(cslex.Ident, first)
}

// newCall reads "= new" and the type it constructs, which when written must
// be typ, the declared type of kind; it returns the token after them.
func (r *tokReader) newCall(kind, typ string) (cslex.Token, error) {
	if err := r.expect("="); err != nil {
		return cslex.Token{}, err
	}
	if t := r.next(); !t.Keyword("new") {
		return cslex.Token{}, fail(t, "not a constructor call")
	}
	t := r.next()
	if t.Kind != cslex.Ident {
		return t, nil
	}
	for _, w := range declTypes[kind] {
		words := strings.Fields(w)
		if text, ok := matchType(r.toks, r.pos-1, words); ok && text == typ {
			r.pos += len(words) - 1
			return r.next(), nil
		}
	}
	return cslex.Token{}, fail(t, "constructs another type than the declared one")
}

// regexDecl reads "= new[ typ](@"...", [replacement,] options)".
func (r *tokReader) regexDecl(kind, typ string) (csSymbol, error) {
	t, err := r.newCall(kind, typ)
	if err != nil {
		return csSymbol{}, err
	}
	if !t.Is(cslex.Punct, "(") {
		return csSymbol{}, fail(t, "not a constructor call")
	}
	pat := r.next()
	if pat.Kind != cslex.String {
		return csSymbol{}, fail(pat, "the pattern is not one string literal")
	}
	sym := csSymbol{pattern: pat.Text}
	if kind == kindReplace {
		if sym.replacement, err = r.replacement(); err != nil {
			return csSymbol{}, err
		}
	}
	if sym.options, err = r.options(); err != nil {
		return csSymbol{}, err
	}
	return sym, nil
}

func (r *tokReader) replacement() (string, error) {
	if err := r.expect(","); err != nil {
		return "", err
	}
	rep := r.next()
	if rep.Kind == cslex.String {
		return rep.Text, nil
	}
	if isName(r.name(rep), "string", "Empty", true) {
		return "", nil
	}
	return "", fail(rep, "the replacement is not a literal")
}

// options reads the constructor's arguments after the pattern and the
// replacement up to its ")": none, or RegexOptions members joined by "|".
func (r *tokReader) options() ([]string, error) {
	t := r.next()
	if t.Is(cslex.Punct, ")") {
		return nil, nil
	}
	if !t.Is(cslex.Punct, ",") {
		return nil, fail(t, "an argument after the pattern is not read (a concatenated pattern?)")
	}
	var opts []string
	for {
		t = r.next()
		parts := r.name(t)
		if len(parts) != 2 || !parts[0].Is(cslex.Ident, "RegexOptions") {
			return nil, fail(t, "the options are not RegexOptions members joined by |")
		}
		opts = append(opts, parts[1].Text)
		switch t = r.next(); {
		case t.Is(cslex.Punct, ")"):
			return opts, nil
		case !t.Is(cslex.Punct, "|"):
			return nil, fail(t, "the options are not RegexOptions members joined by |")
		}
	}
}

// listDecl reads "= new[ typ][(comparer)] { entries }": a HashSet's string
// entries, or a Dictionary's { "key", Value } entries' keys. Any other shape
// is refused, so no entry the reader cannot read drops out of the list.
func (r *tokReader) listDecl(typ string) (csSymbol, error) {
	t, err := r.newCall(kindList, typ)
	if err != nil {
		return csSymbol{}, err
	}
	if t.Is(cslex.Punct, "(") {
		if err := r.comparer(); err != nil {
			return csSymbol{}, err
		}
		t = r.next()
	}
	if !t.Is(cslex.Punct, "{") {
		return csSymbol{}, fail(t, "no collection initializer")
	}
	dict := strings.HasPrefix(typ, "Dictionary<")
	var sym csSymbol
	for t = r.next(); !t.Is(cslex.Punct, "}"); t = r.next() {
		v, err := r.listEntry(t, dict)
		if err != nil {
			return csSymbol{}, err
		}
		sym.values = append(sym.values, v)
		if t = r.next(); t.Is(cslex.Punct, "}") {
			break
		}
		if !t.Is(cslex.Punct, ",") {
			return csSymbol{}, fail(t, "the text after an entry is not read")
		}
	}
	return sym, nil
}

// comparer reads a collection's argument list after its "(": none, or an
// ordinal StringComparer, which finds a lower-case entry as the parser's
// lookup of the lowered extension does.
func (r *tokReader) comparer() error {
	t := r.next()
	if t.Is(cslex.Punct, ")") {
		return nil
	}
	parts := r.name(t)
	if !isName(parts, "StringComparer", "Ordinal", false) && !isName(parts, "StringComparer", "OrdinalIgnoreCase", false) {
		return fail(t, "a constructor argument is not read")
	}
	return r.expect(")")
}

// listEntry reads the entry that starts at t: a string literal, or for a
// Dictionary { "key", Value }, whose key it returns. The parser looks the
// lowered extension up, so an entry must be lower case.
func (r *tokReader) listEntry(t cslex.Token, dict bool) (string, error) {
	if dict {
		if !t.Is(cslex.Punct, "{") {
			return "", fail(t, "an entry is not { key, value }")
		}
		t = r.next()
	}
	if t.Kind != cslex.String {
		return "", fail(t, "an entry is not one string literal")
	}
	if dict {
		if err := r.expect(","); err != nil {
			return "", err
		}
		v := r.next()
		if v.Kind != cslex.Ident {
			return "", fail(v, "the value of an entry is not a name")
		}
		r.name(v)
		if err := r.expect("}"); err != nil {
			return "", err
		}
	}
	if strings.ToLower(t.Text) != t.Text {
		return "", fail(t, "an entry is not lower case")
	}
	return t.Text, nil
}

// enumDecl reads members and their values, implicit ones counting on.
func (r *tokReader) enumDecl() (csSymbol, error) {
	if err := r.expect("{"); err != nil {
		return csSymbol{}, err
	}
	var sym csSymbol
	next := 0
	for t := r.next(); !t.Is(cslex.Punct, "}"); t = r.next() {
		if t.Kind != cslex.Ident {
			return csSymbol{}, fail(t, "an enum member is not read")
		}
		if r.peek().Is(cslex.Punct, "=") {
			r.pos++
			v := r.next()
			n, err := strconv.Atoi(v.Text)
			if v.Kind != cslex.Number || err != nil {
				return csSymbol{}, fail(v, "an enum value is not a number")
			}
			next = n
		}
		sym.members = append(sym.members, enumMember{name: t.Text, value: next})
		next++
		if t = r.next(); t.Is(cslex.Punct, "}") {
			break
		}
		if !t.Is(cslex.Punct, ",") {
			return csSymbol{}, fail(t, "the text after an enum member is not read")
		}
	}
	return sym, nil
}
