package main

import (
	"errors"
	"slices"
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

// extractSymbol reads s's declaration from a C# file.
func extractSymbol(src []byte, s *symbolDecl) (csSymbol, error) {
	lexed, err := cslex.Lex(src)
	if err != nil {
		return csSymbol{}, err
	}
	toks, err := lexed.Code()
	if err != nil {
		return csSymbol{}, err
	}
	sym, _, _, err := readDecl(toks, s)
	return sym, err
}

// readDecl reads s's declaration through its ; (an enum's through its block
// and an optional ;); toks[first:next] are the tokens it read, from the
// declared type on.
func readDecl(toks []cslex.Token, s *symbolDecl) (sym csSymbol, first, next int, err error) {
	d, err := findDecl(toks, s)
	if err != nil {
		return csSymbol{}, 0, 0, err
	}
	r := &tokReader{toks: toks, pos: d.at}
	switch s.Kind {
	case kindRegex, kindReplace:
		sym, err = r.regexDecl(s.Kind, d.typ)
	case kindList:
		sym, err = r.listDecl(d.typ)
	default:
		sym, err = r.enumDecl()
	}
	switch {
	case err != nil:
	case s.Kind != kindEnum:
		err = r.expect(";")
	case r.peek().Is(cslex.Punct, ";"):
		r.pos++
	}
	if err != nil {
		return csSymbol{}, 0, 0, err
	}
	return sym, d.first, r.pos, nil
}

var errRenamed = errors.New("renamed or removed")

// globalOwner is the manifest owner of a declaration in the global namespace.
const globalOwner = "global::"

// decl is where a declaration is: typ is its type's text, first the index
// of the type's first token, at the index after its name, and end the index
// of the token that ends its member's head.
type decl struct {
	typ            string
	first, at, end int
}

// aliased are the names the declaration grammar reads; a using alias of one
// would give the name another meaning.
var aliased = []string{"Regex", "RegexReplace", "RegexOptions", "HashSet", "Dictionary", "StringComparer"}

// findDecl finds s's one declaration among its candidates. None is "renamed
// or removed", so a same-named member anywhere else is never read in its
// place. The one must have a type of s.Kind right after its modifiers and a
// form the readers read: a field initializer's = (an enum: its body).
func findDecl(toks []cslex.Token, s *symbolDecl) (decl, error) {
	found, err := candidates(toks, s)
	switch {
	case err != nil:
		return decl{}, err
	case len(found) == 0:
		return decl{}, errRenamed
	case len(found) > 1:
		return decl{}, fail(toks[found[1].at-1], "declared more than once")
	}
	d := found[0]
	for d.first < d.at-1 && cslex.Modifier(toks[d.first]) {
		d.first++
	}
	for _, typ := range declTypes[s.Kind] {
		words := strings.Fields(typ)
		if text, ok := matchType(toks, d.first, words); ok && d.first+len(words) == d.at-1 {
			d.typ = text
		}
	}
	var form bool
	switch {
	case d.typ == "":
		return decl{}, errRenamed
	case s.Kind == kindEnum:
		form = d.at == d.end && toks[d.end].Is(cslex.Punct, "{")
	default:
		form = d.at < d.end && cslex.Assignment(toks, d.at)
	}
	if !form {
		return decl{}, fail(toks[d.at-1], "declared in a form that is not read")
	}
	return d, nil
}

// aliasHead reports whether head is a using alias of a name the grammar
// reads: [global] using [unsafe] Name = ...
func aliasHead(head []cslex.Token) bool {
	if len(head) > 0 && head[0].Keyword("global") {
		head = head[1:]
	}
	if len(head) == 0 || !head[0].Keyword("using") {
		return false
	}
	if head = head[1:]; len(head) > 0 && head[0].Keyword("unsafe") {
		head = head[1:]
	}
	return len(head) > 1 && slices.ContainsFunc(aliased, func(n string) bool { return head[0].Is(cslex.Ident, n) }) && cslex.Assignment(head, 1)
}

// candidates are the mentions of s.Symbol, before the first assignment, in
// the heads of the members whose owner path is s.Owner (global:: for the
// global namespace) and that are not file-local; a using alias of a name the
// grammar reads is refused anywhere in the file.
func candidates(toks []cslex.Token, s *symbolDecl) ([]decl, error) {
	members, err := cslex.Members(toks)
	if err != nil {
		return nil, err
	}
	owner := s.Owner
	if owner == globalOwner {
		owner = ""
	}
	var found []decl
	for _, m := range members {
		head := toks[m.Head:m.End]
		if aliasHead(head) {
			return nil, fail(head[0], "a using alias of a name the reader interprets")
		}
		if m.Owner != owner || fileLocal(head) {
			continue
		}
		for i, t := range head[:assignAt(head, toks[m.Head:])] {
			if t.Is(cslex.Ident, s.Symbol) {
				found = append(found, decl{first: m.Head, at: m.Head + i + 1, end: m.End})
			}
		}
	}
	return found, nil
}

// fileLocal reports whether head's modifiers make its type file-local.
func fileLocal(head []cslex.Token) bool {
	for _, t := range head {
		switch {
		case t.Keyword("file"):
			return true
		case !cslex.Modifier(t):
			return false
		}
	}
	return false
}

func matchType(toks []cslex.Token, at int, words []string) (string, bool) {
	if at < 0 || at+len(words) > len(toks) {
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
