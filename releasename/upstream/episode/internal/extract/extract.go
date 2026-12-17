// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

// Package extract reads the regular expressions and fixed arrays a Sonarr C#
// donor file declares, and renders them as the Go rule table the episode
// reader runs. It reads only declarations of the form
// `static readonly <type> <Name> = <initializer>;` whose initializer is a
// `new Regex(...)`, `new RegexReplace(...)`, target-typed `new (...)`, an array
// of those or of string literals, or a dictionary initializer whose keys are
// string literals. Anything else in such a declaration is an error, so a donor
// change the table cannot express fails the regeneration test.
package extract

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Regex is one constructor call: a Regex, or a RegexReplace when Replacement
// is set.
type Regex struct {
	Line        int      // donor line of the pattern literal
	Pattern     string   // the pattern as .NET receives it
	Options     []string // RegexOptions member names, in source order
	Replacement *string  // the replacement template; nil for a Regex
}

// Decl is one static readonly declaration.
type Decl struct {
	Name    string
	Line    int
	Regexes []Regex  // a single constructor or an array of them
	Strings []string // a string array, or a dictionary initializer's keys
}

// Parse returns every supported declaration in src by name. A declaration
// whose initializer it cannot read is skipped only when its type is not one of
// Regex, RegexReplace, string[] or a dictionary; otherwise it is an error.
func Parse(src []byte) (map[string]Decl, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	out := map[string]Decl{}
	for i := 0; i+1 < len(toks); i++ {
		if !toks[i].is(kindIdent, "static") || !toks[i+1].is(kindIdent, "readonly") {
			continue
		}
		j := i + 2
		var typ []token
		for j < len(toks) && !toks[j].is(kindPunct, "=") && !toks[j].is(kindPunct, ";") {
			typ = append(typ, toks[j])
			j++
		}
		if j >= len(toks) || !toks[j].is(kindPunct, "=") || len(typ) < 2 {
			continue
		}
		name := typ[len(typ)-1]
		if name.kind != kindIdent {
			continue
		}
		if !supportedType(typ[:len(typ)-1]) {
			continue
		}
		p := &parser{toks: toks, pos: j + 1}
		d, err := p.initializer()
		if err != nil {
			return nil, fmt.Errorf("line %d, %s: %w", name.line, name.text, err)
		}
		if !p.at(kindPunct, ";") {
			return nil, fmt.Errorf("line %d, %s: want ; after the initializer, got %q", name.line, name.text, p.peek().text)
		}
		d.Name, d.Line = name.text, name.line
		if _, dup := out[d.Name]; dup {
			return nil, fmt.Errorf("line %d: %s declared twice", d.Line, d.Name)
		}
		out[d.Name] = d
		i = p.pos
	}
	return out, nil
}

func supportedType(typ []token) bool {
	switch typ[0].text {
	case "Regex", "RegexReplace", "string", "Dictionary":
		return true
	}
	return false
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
	var d Decl
	switch {
	case p.at(kindPunct, "["): // new[] { ... }
		p.pos++
		if err := p.expect(kindPunct, "]"); err != nil {
			return d, err
		}
		return p.arrayBody()
	case p.at(kindPunct, "("): // target-typed new (...), maybe with a collection initializer
		args, err := p.args()
		if err != nil {
			return d, err
		}
		if p.at(kindPunct, "{") {
			keys, err := p.dictionaryBody()
			d.Strings = keys
			return d, err
		}
		r, err := regexFromArgs(args)
		d.Regexes = []Regex{r}
		return d, err
	case p.peek().kind == kindIdent:
		typ := p.peek().text
		p.pos++
		if p.at(kindPunct, "[") {
			p.pos++
			if err := p.expect(kindPunct, "]"); err != nil {
				return d, err
			}
			return p.arrayBody()
		}
		if typ != "Regex" && typ != "RegexReplace" {
			return d, fmt.Errorf("unsupported constructor %s", typ)
		}
		args, err := p.args()
		if err != nil {
			return d, err
		}
		r, err := regexFromArgs(args)
		if (r.Replacement != nil) != (typ == "RegexReplace") && err == nil {
			err = fmt.Errorf("%s with %d arguments", typ, len(args))
		}
		d.Regexes = []Regex{r}
		return d, err
	}
	return d, fmt.Errorf("unsupported initializer at %q", p.peek().text)
}

// arrayBody reads { item, item, ... } where every item is a constructor or
// every item is a string literal.
func (p *parser) arrayBody() (Decl, error) {
	var d Decl
	if err := p.expect(kindPunct, "{"); err != nil {
		return d, err
	}
	for !p.at(kindPunct, "}") {
		switch {
		case p.peek().kind == kindString:
			if d.Regexes != nil {
				return d, errors.New("array mixes strings and constructors")
			}
			d.Strings = append(d.Strings, p.peek().text)
			p.pos++
		case p.at(kindIdent, "new"):
			if d.Strings != nil {
				return d, errors.New("array mixes strings and constructors")
			}
			item, err := p.initializer()
			if err != nil {
				return d, err
			}
			if len(item.Regexes) != 1 {
				return d, errors.New("array item is not one constructor")
			}
			d.Regexes = append(d.Regexes, item.Regexes[0])
		default:
			return d, fmt.Errorf("line %d: unsupported array item %q", p.peek().line, p.peek().text)
		}
		if p.at(kindPunct, ",") {
			p.pos++
			continue
		}
		if !p.at(kindPunct, "}") {
			return d, fmt.Errorf("line %d: want , or } in an array, got %q", p.peek().line, p.peek().text)
		}
	}
	p.pos++
	return d, nil
}

// dictionaryBody reads { { "key", Value }, ... } and returns the keys.
func (p *parser) dictionaryBody() ([]string, error) {
	if err := p.expect(kindPunct, "{"); err != nil {
		return nil, err
	}
	var keys []string
	for !p.at(kindPunct, "}") {
		if err := p.expect(kindPunct, "{"); err != nil {
			return nil, err
		}
		if p.peek().kind != kindString {
			return nil, fmt.Errorf("line %d: dictionary key is not a string literal", p.peek().line)
		}
		keys = append(keys, p.peek().text)
		p.pos++
		for !p.at(kindPunct, "}") {
			if p.peek().kind == kindEOF {
				return nil, errors.New("unterminated dictionary entry")
			}
			p.pos++
		}
		p.pos++
		if p.at(kindPunct, ",") {
			p.pos++
		}
	}
	p.pos++
	return keys, nil
}

type arg []token

// args reads a parenthesised, comma-separated argument list.
func (p *parser) args() ([]arg, error) {
	if err := p.expect(kindPunct, "("); err != nil {
		return nil, err
	}
	var out []arg
	var cur arg
	depth := 0
	for {
		t := p.peek()
		switch {
		case t.kind == kindEOF:
			return nil, errors.New("unterminated argument list")
		case t.is(kindPunct, "("):
			depth++
		case t.is(kindPunct, ")"):
			if depth == 0 {
				p.pos++
				if len(cur) > 0 {
					out = append(out, cur)
				}
				return out, nil
			}
			depth--
		case t.is(kindPunct, ",") && depth == 0:
			out = append(out, cur)
			cur = nil
			p.pos++
			continue
		}
		cur = append(cur, t)
		p.pos++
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

func options(a arg) ([]string, error) {
	var out []string
	for i := 0; i < len(a); {
		if i > 0 {
			if !a[i].is(kindPunct, "|") {
				return nil, fmt.Errorf("line %d: unsupported options expression %q", a[i].line, a[i].text)
			}
			i++
		}
		if i+2 >= len(a) || !a[i].is(kindIdent, "RegexOptions") || !a[i+1].is(kindPunct, ".") || a[i+2].kind != kindIdent {
			return nil, errors.New("options are not RegexOptions members joined by |")
		}
		out = append(out, a[i+2].text)
		i += 3
	}
	return out, nil
}

type kind uint8

const (
	kindEOF kind = iota
	kindIdent
	kindString
	kindNumber
	kindPunct
	kindInterp
)

type token struct {
	text string
	line int
	kind kind
}

func (t token) is(k kind, text string) bool { return t.kind == k && t.text == text }

// tokenize splits C# source into identifiers, numbers, string literals (their
// value) and one-rune punctuation, dropping comments and whitespace.
func tokenize(src []byte) ([]token, error) {
	s := string(src)
	if !utf8.ValidString(s) {
		return nil, errors.New("donor file is not UTF-8")
	}
	var out []token
	line := 1
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated comment", line)
			}
			line += strings.Count(s[i:i+2+end], "\n")
			i += end + 4
		case strings.HasPrefix(s[i:], `@"`):
			v, n, err := verbatim(s[i+2:])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			out = append(out, token{kind: kindString, text: v, line: line})
			line += strings.Count(s[i:i+2+n], "\n")
			i += 2 + n
		case c == '"':
			v, n, err := regular(s[i+1:])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			out = append(out, token{kind: kindString, text: v, line: line})
			i += 1 + n
		case strings.HasPrefix(s[i:], `$"`), strings.HasPrefix(s[i:], `$@"`), strings.HasPrefix(s[i:], `@$"`):
			// Code bodies log with interpolated strings; one is a token no
			// declaration this package reads may hold.
			n, err := interpolated(s[i:])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", line, err)
			}
			out = append(out, token{kind: kindInterp, line: line})
			line += strings.Count(s[i:i+n], "\n")
			i += n
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated char literal", line)
			}
			out = append(out, token{kind: kindPunct, text: s[i : i+end+2], line: line})
			i += end + 2
		case isIdentStart(c):
			j := i + 1
			for j < len(s) && (isIdentStart(s[j]) || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			out = append(out, token{kind: kindIdent, text: s[i:j], line: line})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.' || isIdentStart(s[j])) {
				j++
			}
			out = append(out, token{kind: kindNumber, text: s[i:j], line: line})
			i = j
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			out = append(out, token{kind: kindPunct, text: string(r), line: line})
			i += n
		}
	}
	return out, nil
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// interpolated returns the length of the interpolated string at the start of
// s: its holes are skipped up to their closing brace, a string literal inside
// a hole included.
func interpolated(s string) (int, error) {
	verb := strings.HasPrefix(s, `$@"`) || strings.HasPrefix(s, `@$"`)
	i := strings.IndexByte(s, '"') + 1
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\' && !verb:
			i += 2
		case c == '"' && verb && i+1 < len(s) && s[i+1] == '"':
			i += 2
		case c == '"':
			return i + 1, nil
		case c == '{' && i+1 < len(s) && s[i+1] == '{':
			i += 2
		case c == '{':
			depth := 1
			for i++; i < len(s) && depth > 0; i++ {
				switch s[i] {
				case '{':
					depth++
				case '}':
					depth--
				case '"':
					_, n, err := regular(s[i+1:])
					if err != nil {
						return 0, err
					}
					i += n
				}
			}
		default:
			i++
		}
	}
	return 0, errors.New("unterminated interpolated string")
}

// verbatim reads the body of @"..." where "" is a quote; it returns the value
// and the bytes consumed, the closing quote included.
func verbatim(s string) (string, int, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '"' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '"' {
			b.WriteByte('"')
			i++
			continue
		}
		return b.String(), i + 1, nil
	}
	return "", 0, errors.New("unterminated verbatim string")
}

// regular reads the body of "..." with C#'s simple escapes; it returns the
// value and the bytes consumed, the closing quote included.
func regular(s string) (string, int, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), i + 1, nil
		case '\n':
			return "", 0, errors.New("newline in a string literal")
		case '\\':
			if i+1 >= len(s) {
				return "", 0, errors.New("unterminated escape")
			}
			i++
			switch e := s[i]; e {
			case '"', '\\', '\'':
				b.WriteByte(e)
			case '0':
				b.WriteByte(0)
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if i+4 >= len(s) {
					return "", 0, errors.New("short \\u escape")
				}
				v, err := strconv.ParseUint(s[i+1:i+5], 16, 16)
				if err != nil {
					return "", 0, fmt.Errorf("bad \\u escape: %w", err)
				}
				b.WriteRune(rune(v))
				i += 4
			default:
				return "", 0, fmt.Errorf("unsupported escape \\%c", e)
			}
		default:
			b.WriteByte(s[i])
		}
	}
	return "", 0, errors.New("unterminated string")
}
