// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// Package extract reads the regular expressions and fixed arrays a Sonarr C#
// donor file declares, and renders them as the Go rule table the episode
// reader runs. It reads only declarations of the form
// `static readonly <type> <Name> = <initializer>;` of type Regex,
// RegexReplace, string[] or a dictionary, whose initializer is a
// `new Regex(...)`, `new RegexReplace(...)`, target-typed `new (...)`, an array
// of those or of string literals, or a dictionary initializer (ordinal or
// OrdinalIgnoreCase) whose keys are string literals. Anything else in such a
// declaration is an error, so a donor change the table cannot express fails
// the regeneration test.
package extract

import (
	"errors"
	"fmt"
	"slices"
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
	Values  []string // a dictionary initializer's values as written, one per key
	Line    int
	Dict    bool // a dictionary initializer
	Fold    bool // a dictionary whose keys compare OrdinalIgnoreCase
}

const (
	typeRegex        = "Regex"
	typeRegexReplace = "RegexReplace"
)

var readTypes = []string{typeRegex, typeRegexReplace, "string", "Dictionary"}

// Parse returns every declaration of a read type in src, by name.
func Parse(src []byte) (map[string]Decl, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	out := map[string]Decl{}
	for i := 0; i+1 < len(toks); i++ {
		name, init, ok := declaration(toks, i)
		if !ok {
			continue
		}
		p := &parser{toks: toks, pos: init}
		d, err := p.initializer()
		if err == nil && !p.at(kindPunct, ";") {
			err = fmt.Errorf("want ; after the initializer, got %q", p.peek().text)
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
	keys, values, err := p.dictionaryBody()
	return Decl{Strings: keys, Values: values, Dict: true, Fold: fold}, err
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

// dictionaryBody reads { { "key", Value }, ... }.
func (p *parser) dictionaryBody() (keys, values []string, err error) {
	if err := p.expect(kindPunct, "{"); err != nil {
		return nil, nil, err
	}
	for !p.at(kindPunct, "}") {
		if err := p.expect(kindPunct, "{"); err != nil {
			return nil, nil, err
		}
		if p.peek().kind != kindString {
			return nil, nil, fmt.Errorf("line %d: dictionary key is not a string literal", p.peek().line)
		}
		keys = append(keys, p.peek().text)
		p.pos++
		if err := p.expect(kindPunct, ","); err != nil {
			return nil, nil, err
		}
		var value strings.Builder
		for !p.at(kindPunct, "}") {
			if p.peek().kind == kindEOF {
				return nil, nil, errors.New("unterminated dictionary entry")
			}
			value.WriteString(p.peek().text)
			p.pos++
		}
		values = append(values, value.String())
		p.pos++
		if p.at(kindPunct, ",") {
			p.pos++
		}
	}
	p.pos++
	return keys, values, nil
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
	case typ == "string" && d.Regexes == nil:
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
	case len(a) == 3 && a[0].is(kindIdent, "string") && a[1].is(kindPunct, ".") && a[2].is(kindIdent, "Empty"):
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
