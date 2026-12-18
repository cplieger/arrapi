// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// Package extract reads the regular expressions and fixed arrays a Sonarr C#
// donor file declares, and renders them as the Go rule table the episode
// reader runs. It reads only declarations of the form
// `static readonly <type> <Name> = <initializer>;` of type Regex,
// RegexReplace, string[] or a dictionary, whose initializer is a
// `new Regex(...)`, `new RegexReplace(...)`, target-typed `new (...)`, an array
// of those or of string literals, or a dictionary initializer (ordinal or
// OrdinalIgnoreCase) whose keys are string literals; and a diacritic
// provider's `public IDictionary<char, string> Provide() { return new
// Dictionary<char, string> { ... }; }`, whose entries are a char and a string
// literal, as the declaration Provide. Anything else in such a declaration,
// or a Provide of any other form, is an error, so a donor change the table
// cannot express fails the regeneration test.
package extract

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Regex is one constructor call: a Regex, or a RegexReplace when Replacement
// is set.
type Regex struct {
	Replacement *string  // the replacement template; nil for a Regex
	Pattern     string   // the pattern as .NET receives it
	Options     []string // RegexOptions member names, in source order
	Line        int      // donor line of the pattern literal
}

// Decl is one static readonly declaration.
type Decl struct {
	Name    string
	Regexes []Regex  // a single constructor or an array of them
	Strings []string // a string array, or a dictionary initializer's keys
	Values  []string // a dictionary initializer's values as written, one per key; a provider's string values
	Line    int
	Dict    bool // a dictionary initializer
	Fold    bool // a dictionary whose keys compare OrdinalIgnoreCase
	Chars   bool // a provider's dictionary, keyed by char
}

const (
	typeRegex        = "Regex"
	typeRegexReplace = "RegexReplace"
	typeString       = "string"
	typeDictionary   = "Dictionary"
)

var readTypes = []string{typeRegex, typeRegexReplace, typeString, typeDictionary}

// Parse returns every declaration of a read type in src, by name.
func Parse(src []byte) (map[string]Decl, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	out := map[string]Decl{}
	for i := 0; i+1 < len(toks); i++ {
		name, init, provides, err := opening(toks, i)
		if err != nil {
			return nil, err
		}
		if init == 0 {
			continue
		}
		p := &parser{toks: toks, pos: init}
		d, err := p.initializer()
		if err == nil {
			err = p.end(provides)
		}
		if err != nil {
			return nil, fmt.Errorf("line %d, %s: %w", name.line, name.text, err)
		}
		if _, dup := out[name.text]; dup {
			return nil, fmt.Errorf("line %d: %s declared twice", name.line, name.text)
		}
		d.Name, d.Line = name.text, name.line
		out[d.Name] = d
		i = p.pos
	}
	return out, nil
}

// opening reads what toks[i] opens: a read declaration or a provider, with
// the name token and the initializer's first index; init is 0 for neither. A
// Provide call or declaration of any other form than providerForm is an
// error.
func opening(toks []token, i int) (name token, init int, provides bool, err error) {
	if name, init, ok := declaration(toks, i); ok {
		return name, init, false, nil
	}
	if !toks[i].is(kindIdent, "Provide") || !toks[i+1].is(kindPunct, "(") {
		return token{}, 0, false, nil
	}
	if init, ok := provider(toks, i); ok {
		return toks[i], init, true, nil
	}
	return token{}, 0, false, fmt.Errorf("line %d: a Provide that is not `%s ... }`", toks[i].line, providerForm)
}

// declaration reports whether toks[i:] opens `static readonly <type> <name> =`
// of a read type, with the name token and the initializer's first index.
func declaration(toks []token, i int) (token, int, bool) {
	if !toks[i].is(kindIdent, "static") || !toks[i+1].is(kindIdent, "readonly") {
		return token{}, 0, false
	}
	j := i + 2
	for j < len(toks) && !toks[j].is(kindPunct, "=") && !toks[j].is(kindPunct, ";") {
		j++
	}
	if j >= len(toks) || !toks[j].is(kindPunct, "=") || j-i < 4 {
		return token{}, 0, false
	}
	name := toks[j-1]
	if name.kind != kindIdent || !slices.Contains(readTypes, toks[i+2].text) {
		return token{}, 0, false
	}
	return name, j + 1, true
}

// providerForm is the one Provide the table reads, up to its initializer.
const providerForm = "public IDictionary<char, string> Provide() { return"

// providerOpen is providerForm's tokens; Provide is at providerName.
var providerOpen = []token{
	{kind: kindIdent, text: "public"},
	{kind: kindIdent, text: "IDictionary"},
	{kind: kindPunct, text: "<"},
	{kind: kindIdent, text: "char"},
	{kind: kindPunct, text: ","},
	{kind: kindIdent, text: typeString},
	{kind: kindPunct, text: ">"},
	{kind: kindIdent, text: "Provide"},
	{kind: kindPunct, text: "("},
	{kind: kindPunct, text: ")"},
	{kind: kindPunct, text: "{"},
	{kind: kindIdent, text: "return"},
}

const providerName = 7

// provider reports whether the Provide at toks[i] opens providerForm, with
// the initializer's first index.
func provider(toks []token, i int) (int, bool) {
	start := i - providerName
	if start < 0 || start+len(providerOpen) > len(toks) {
		return 0, false
	}
	for k, t := range providerOpen {
		if !toks[start+k].is(t.kind, t.text) {
			return 0, false
		}
	}
	return start + len(providerOpen), true
}

type parser struct {
	toks []token
	pos  int
}

func (p *parser) peek() token {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return token{kind: kindEOF}
}

func (p *parser) at(k kind, text string) bool { return p.peek().is(k, text) }

func (p *parser) expect(k kind, text string) error {
	if !p.at(k, text) {
		return fmt.Errorf("line %d: want %q, got %q", p.peek().line, text, p.peek().text)
	}
	p.pos++
	return nil
}

// end checks what follows an initializer: its ;, and for a provider the }
// closing its method right after it.
func (p *parser) end(provides bool) error {
	if !p.at(kindPunct, ";") {
		return fmt.Errorf("want ; after the initializer, got %q", p.peek().text)
	}
	if provides && (p.pos+1 >= len(p.toks) || !p.toks[p.pos+1].is(kindPunct, "}")) {
		return errors.New("the provider does more than return its dictionary")
	}
	return nil
}

// initializer reads `new ...` up to, not including, the closing ;.
func (p *parser) initializer() (Decl, error) {
	if err := p.expect(kindIdent, "new"); err != nil {
		return Decl{}, err
	}
	typ := ""
	if p.peek().kind == kindIdent {
		typ = p.peek().text
		p.pos++
	}
	if p.at(kindPunct, "[") { // new[] { ... } or new T[] { ... }
		return p.array(typ)
	}
	if typ == typeDictionary {
		return p.charDictionary()
	}
	if typ != "" && typ != typeRegex && typ != typeRegexReplace {
		return Decl{}, fmt.Errorf("unsupported constructor %s", typ)
	}
	args, err := p.args()
	if err != nil {
		return Decl{}, err
	}
	if typ == "" && p.at(kindPunct, "{") { // a target-typed dictionary
		return p.dictionary(args)
	}
	r, err := regexFromArgs(args)
	if err == nil && typ != "" && (r.Replacement != nil) != (typ == typeRegexReplace) {
		err = fmt.Errorf("%s with %d arguments", typ, len(args))
	}
	return Decl{Regexes: []Regex{r}}, err
}

// array reads [] { ... } after new or new T, checking T against the items.
func (p *parser) array(typ string) (Decl, error) {
	p.pos++
	if err := p.expect(kindPunct, "]"); err != nil {
		return Decl{}, err
	}
	d, err := p.arrayBody()
	if err == nil {
		err = arrayType(typ, &d)
	}
	return d, err
}

// dictionary reads a target-typed dictionary's { ... } after its arguments:
// none (ordinal keys) or the OrdinalIgnoreCase comparer.
func (p *parser) dictionary(args []arg) (Decl, error) {
	fold := len(args) == 1 && argText(args[0]) == ordinalIgnoreCase
	if len(args) > 0 && !fold {
		return Decl{}, errors.New("a dictionary takes no argument or only " + ordinalIgnoreCase)
	}
	keys, values, err := p.dictionaryBody(kindString, false)
	if err == nil {
		err = distinctKeys(keys, fold)
	}
	return Decl{Strings: keys, Values: values, Dict: true, Fold: fold}, err
}

// charDictionary reads `<char, string> { { 'c', "s" }, ... }` after
// `new Dictionary`.
func (p *parser) charDictionary() (Decl, error) {
	for _, t := range []token{{kind: kindPunct, text: "<"}, {kind: kindIdent, text: "char"}, {kind: kindPunct, text: ","}, {kind: kindIdent, text: typeString}, {kind: kindPunct, text: ">"}} {
		if err := p.expect(t.kind, t.text); err != nil {
			return Decl{}, err
		}
	}
	keys, values, err := p.dictionaryBody(kindChar, true)
	if err == nil {
		err = distinctKeys(keys, false)
	}
	return Decl{Strings: keys, Values: values, Dict: true, Chars: true}, err
}

// distinctKeys refuses a key the dictionary already holds, on which the
// collection initializer's Add throws; fold compares as OrdinalIgnoreCase.
func distinctKeys(keys []string, fold bool) error {
	seen := map[string]bool{}
	for _, k := range keys {
		if fold {
			k = strings.ToUpper(k)
		}
		if seen[k] {
			return fmt.Errorf("dictionary key %q added twice", k)
		}
		seen[k] = true
	}
	return nil
}

// arrayBody reads { item, item, ... } where every item is a constructor or
// every item is a string literal.
func (p *parser) arrayBody() (Decl, error) {
	var d Decl
	if err := p.expect(kindPunct, "{"); err != nil {
		return d, err
	}
	for !p.at(kindPunct, "}") {
		if err := p.arrayItem(&d); err != nil {
			return d, err
		}
		if p.at(kindPunct, ",") {
			p.pos++
		} else if !p.at(kindPunct, "}") {
			return d, fmt.Errorf("line %d: want , or } in an array, got %q", p.peek().line, p.peek().text)
		}
	}
	p.pos++
	return d, nil
}

func (p *parser) arrayItem(d *Decl) error {
	switch {
	case p.peek().kind == kindString && d.Regexes == nil:
		d.Strings = append(d.Strings, p.peek().text)
		p.pos++
		return nil
	case p.at(kindIdent, "new") && d.Strings == nil:
		item, err := p.initializer()
		if err != nil {
			return err
		}
		if len(item.Regexes) != 1 {
			return errors.New("array item is not one constructor")
		}
		d.Regexes = append(d.Regexes, item.Regexes[0])
		return nil
	}
	return fmt.Errorf("line %d: unsupported array item %q", p.peek().line, p.peek().text)
}

// dictionaryBody reads { { key, value }, ... }: each key one literal of the
// key kind, each value one string literal when literal is set, else its
// tokens as written (entryValue).
func (p *parser) dictionaryBody(key kind, literal bool) (keys, values []string, err error) {
	if err := p.expect(kindPunct, "{"); err != nil {
		return nil, nil, err
	}
	for !p.at(kindPunct, "}") {
		if err := p.expect(kindPunct, "{"); err != nil {
			return nil, nil, err
		}
		if p.peek().kind != key {
			return nil, nil, fmt.Errorf("line %d: dictionary key %q is not the literal its type takes", p.peek().line, p.peek().text)
		}
		keys = append(keys, p.peek().text)
		p.pos++
		if err := p.expect(kindPunct, ","); err != nil {
			return nil, nil, err
		}
		value, err := p.entryValue(literal)
		if err != nil {
			return nil, nil, err
		}
		values = append(values, value)
		p.pos++
		if p.at(kindPunct, ",") {
			p.pos++
		}
	}
	p.pos++
	return keys, values, nil
}

// entryValue reads a dictionary entry's value up to its closing }: one string
// literal when literal is set, else its tokens as written, a string or char
// literal in its quotes, so an int map refuses "1" and '1'.
func (p *parser) entryValue(literal bool) (string, error) {
	if literal {
		v := p.peek()
		if v.kind != kindString {
			return "", fmt.Errorf("line %d: dictionary value %q is not a string literal", v.line, v.text)
		}
		p.pos++
		if !p.at(kindPunct, "}") {
			return "", fmt.Errorf("line %d: want } after the value, got %q", p.peek().line, p.peek().text)
		}
		return v.text, nil
	}
	var value strings.Builder
	for !p.at(kindPunct, "}") {
		if p.peek().kind == kindEOF {
			return "", errors.New("unterminated dictionary entry")
		}
		switch t := p.peek(); t.kind {
		case kindString:
			value.WriteString(strconv.Quote(t.text))
		case kindChar:
			value.WriteString("'" + t.text + "'")
		default:
			value.WriteString(t.text)
		}
		p.pos++
	}
	return value.String(), nil
}

type arg []token

// ordinalIgnoreCase is the one dictionary comparer the table can express:
// its keys are read lower-cased.
const ordinalIgnoreCase = "StringComparer.OrdinalIgnoreCase"

func argText(a arg) string {
	var b strings.Builder
	for _, t := range a {
		b.WriteString(t.text)
	}
	return b.String()
}

// arrayType checks an array's declared element type against its items.
func arrayType(typ string, d *Decl) error {
	switch {
	case typ == "":
	case typ == typeString && d.Regexes == nil:
	case typ == typeRegex && d.Strings == nil && !slices.ContainsFunc(d.Regexes, func(r Regex) bool { return r.Replacement != nil }):
	case typ == typeRegexReplace && d.Strings == nil && !slices.ContainsFunc(d.Regexes, func(r Regex) bool { return r.Replacement == nil }):
	default:
		return fmt.Errorf("unsupported array of %s", typ)
	}
	return nil
}

// args reads a parenthesised, comma-separated argument list.
func (p *parser) args() ([]arg, error) {
	if err := p.expect(kindPunct, "("); err != nil {
		return nil, err
	}
	var out []arg
	var cur arg
	for depth := 0; ; p.pos++ {
		t := p.peek()
		switch {
		case t.kind == kindEOF:
			return nil, errors.New("unterminated argument list")
		case t.is(kindPunct, ")") && depth == 0:
			p.pos++
			if len(cur) > 0 {
				out = append(out, cur)
			}
			return out, nil
		case t.is(kindPunct, ",") && depth == 0:
			out, cur = append(out, cur), nil
			continue
		case t.is(kindPunct, "("):
			depth++
		case t.is(kindPunct, ")"):
			depth--
		}
		cur = append(cur, t)
	}
}

func regexFromArgs(args []arg) (Regex, error) {
	var r Regex
	if len(args) == 0 || len(args) > 3 {
		return r, fmt.Errorf("constructor with %d arguments", len(args))
	}
	pat := args[0]
	if len(pat) != 1 || pat[0].kind != kindString {
		return r, errors.New("pattern is not one string literal")
	}
	r.Line, r.Pattern = pat[0].line, pat[0].text
	rest := args[1:]
	if len(rest) == 2 {
		repl, err := replacement(rest[0])
		if err != nil {
			return r, err
		}
		r.Replacement = &repl
		rest = rest[1:]
	}
	if len(rest) == 1 {
		opts, err := options(rest[0])
		if err != nil {
			return r, err
		}
		r.Options = opts
	}
	return r, nil
}

func replacement(a arg) (string, error) {
	switch {
	case len(a) == 1 && a[0].kind == kindString:
		return a[0].text, nil
	case len(a) == 3 && a[0].is(kindIdent, typeString) && a[1].is(kindPunct, ".") && a[2].is(kindIdent, "Empty"):
		return "", nil
	}
	return "", errors.New("replacement is neither a string literal nor string.Empty")
}

// options reads RegexOptions members joined by |.
func options(a arg) ([]string, error) {
	var out []string
	for i := 0; i < len(a); i += 4 {
		if i+2 >= len(a) || !a[i].is(kindIdent, "RegexOptions") || !a[i+1].is(kindPunct, ".") || a[i+2].kind != kindIdent {
			return nil, errors.New("options are not RegexOptions members joined by |")
		}
		if i+3 < len(a) && !a[i+3].is(kindPunct, "|") {
			return nil, fmt.Errorf("line %d: unsupported options expression %q", a[i+3].line, a[i+3].text)
		}
		out = append(out, a[i+2].text)
	}
	return out, nil
}
