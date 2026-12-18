// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package extract

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type kind uint8

const (
	kindEOF kind = iota
	kindIdent
	kindString
	kindNumber
	kindPunct
	kindChar   // a char literal: its value, one UTF-16 unit
	kindInterp // an interpolated string, which no read declaration may hold
)

type token struct {
	text string
	line int
	kind kind
}

func (t token) is(k kind, text string) bool { return t.kind == k && t.text == text }

// lexer splits C# source into identifiers, numbers, string and char literals
// (their value) and one-rune punctuation, dropping comments and whitespace.
type lexer struct {
	s    string
	out  []token
	i    int
	line int
}

func tokenize(src []byte) ([]token, error) {
	if !utf8.Valid(src) {
		return nil, errors.New("donor file is not UTF-8")
	}
	l := &lexer{s: string(src), line: 1}
	for l.i < len(l.s) {
		if err := l.next(); err != nil {
			return nil, fmt.Errorf("line %d: %w", l.line, err)
		}
	}
	return l.out, nil
}

func (l *lexer) emit(k kind, text string) {
	l.out = append(l.out, token{kind: k, text: text, line: l.line})
}

// advance moves past n bytes, counting the newlines it crosses.
func (l *lexer) advance(n int) {
	l.line += strings.Count(l.s[l.i:l.i+n], "\n")
	l.i += n
}

func (l *lexer) next() error {
	rest := l.s[l.i:]
	if skipped, err := l.skip(rest); skipped || err != nil {
		return err
	}
	switch c := rest[0]; {
	case strings.HasPrefix(rest, `"""`), strings.HasPrefix(rest, `$"""`), strings.HasPrefix(rest, "$$"):
		return errors.New("raw string literals are not read")
	case strings.HasPrefix(rest, `$"`), strings.HasPrefix(rest, `$@"`), strings.HasPrefix(rest, `@$"`):
		n, err := interpolated(rest)
		if err != nil {
			return err
		}
		l.emit(kindInterp, "")
		l.advance(n)
	case strings.HasPrefix(rest, `@"`):
		return l.literal(kindString, 2, verbatim)
	case c == '"':
		return l.literal(kindString, 1, regular)
	case c == '\'':
		return l.literal(kindChar, 1, char)
	case c == '#' && conditional(rest[1:]):
		return errors.New("conditional compilation is not read")
	case isIdentStart(c), c >= '0' && c <= '9':
		l.word()
	default:
		r, n := utf8.DecodeRuneInString(rest)
		l.emit(kindPunct, string(r))
		l.advance(n)
	}
	return nil
}

// skip moves past white space or a comment at the start of rest.
func (l *lexer) skip(rest string) (bool, error) {
	switch {
	case strings.ContainsRune(" \t\r\n", rune(rest[0])):
		l.advance(1)
	case strings.HasPrefix(rest, "//"):
		end := strings.IndexByte(rest, '\n')
		if end < 0 {
			end = len(rest)
		}
		l.advance(end)
	case strings.HasPrefix(rest, "/*"):
		end := strings.Index(rest[2:], "*/")
		if end < 0 {
			return false, errors.New("unterminated comment")
		}
		l.advance(end + 4)
	default:
		return false, nil
	}
	return true, nil
}

// literal reads a string or char literal whose body starts after the prefix.
func (l *lexer) literal(k kind, prefix int, body func(string) (string, int, error)) error {
	v, n, err := body(l.s[l.i+prefix:])
	if err != nil {
		return err
	}
	l.emit(k, v)
	l.advance(prefix + n)
	return nil
}

// word reads an identifier or a number.
func (l *lexer) word() {
	j := l.i + 1
	for j < len(l.s) && (isIdentStart(l.s[j]) || l.s[j] >= '0' && l.s[j] <= '9' || l.s[j] == '.' && isDigit(l.s[l.i])) {
		j++
	}
	k := kindIdent
	if isDigit(l.s[l.i]) {
		k = kindNumber
	}
	l.emit(k, l.s[l.i:j])
	l.i = j
}

// conditional reports whether the directive after a "#" is #if, #elif,
// #else or #endif, whose inactive branch the reader cannot tell apart.
func conditional(s string) bool {
	s = strings.TrimLeft(s, " \t")
	n := 0
	for n < len(s) && isIdentStart(s[n]) {
		n++
	}
	switch s[:n] {
	case "if", "elif", "else", "endif":
		return true
	}
	return false
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// interpolated returns the length of the interpolated string at the start of
// s; its holes are skipped to their closing brace.
func interpolated(s string) (int, error) {
	verb := strings.HasPrefix(s, `$@"`) || strings.HasPrefix(s, `@$"`)
	for i := strings.IndexByte(s, '"') + 1; i < len(s); {
		switch {
		case s[i] == '\\' && !verb, strings.HasPrefix(s[i:], `""`) && verb, strings.HasPrefix(s[i:], "{{"):
			i += 2
		case s[i] == '"':
			return i + 1, nil
		case s[i] == '{':
			n, err := hole(s[i+1:])
			if err != nil {
				return 0, err
			}
			i += 1 + n
		default:
			i++
		}
	}
	return 0, errors.New("unterminated interpolated string")
}

// hole returns the length of an interpolation hole up to and with its
// closing brace; a string literal inside it is skipped whole.
func hole(s string) (int, error) {
	depth := 1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, nil
			}
		case '"':
			if strings.HasPrefix(s[i:], `"""`) {
				return 0, errors.New("raw string literals are not read")
			}
			_, n, err := regular(s[i+1:])
			if err != nil {
				return 0, err
			}
			i += n
		}
	}
	return 0, errors.New("unterminated interpolation hole")
}

// verbatim reads the body of @"..." where "" is a quote; it returns the value
// and the bytes consumed, the closing quote included.
func verbatim(s string) (value string, consumed int, err error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] != '"':
			b.WriteByte(s[i])
		case i+1 < len(s) && s[i+1] == '"':
			b.WriteByte('"')
			i++
		default:
			return b.String(), i + 1, nil
		}
	}
	return "", 0, errors.New("unterminated verbatim string")
}

// regular reads the body of "..." with C#'s simple escapes; it returns the
// value and the bytes consumed, the closing quote included.
func regular(s string) (value string, consumed int, err error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), i + 1, nil
		case '\n':
			return "", 0, errors.New("newline in a string literal")
		case '\\':
			n, err := escape(&b, s[i+1:])
			if err != nil {
				return "", 0, err
			}
			i += n
		default:
			b.WriteByte(s[i])
		}
	}
	return "", 0, errors.New("unterminated string")
}

// char reads the body of '...': one UTF-16 unit, written or escaped; it
// returns the value and the bytes consumed, the closing quote included.
func char(s string) (value string, consumed int, err error) {
	var b strings.Builder
	var n int
	if strings.HasPrefix(s, `\`) {
		if n, err = escape(&b, s[1:]); err != nil {
			return "", 0, err
		}
		n++
	} else {
		r, size := utf8.DecodeRuneInString(s)
		if r == '\'' || r == '\n' || r > 0xFFFF {
			return "", 0, errors.New("char literal is not one UTF-16 unit")
		}
		b.WriteRune(r)
		n = size
	}
	if !strings.HasPrefix(s[n:], "'") {
		return "", 0, errors.New("unterminated char literal")
	}
	return b.String(), n + 1, nil
}

var simpleEscapes = map[byte]byte{'"': '"', '\\': '\\', '\'': '\'', '0': 0, 'n': '\n', 'r': '\r', 't': '\t'}

// escape writes the escape that starts s (after the backslash) and returns
// the bytes it took.
func escape(b *strings.Builder, s string) (int, error) {
	if s == "" {
		return 0, errors.New("unterminated escape")
	}
	if c, ok := simpleEscapes[s[0]]; ok {
		b.WriteByte(c)
		return 1, nil
	}
	if s[0] != 'u' || len(s) < 5 {
		return 0, fmt.Errorf("unsupported escape \\%c", s[0])
	}
	v, err := strconv.Unquote(`"\u` + s[1:5] + `"`)
	if err != nil {
		return 0, fmt.Errorf("bad \\u escape: %w", err)
	}
	b.WriteString(v)
	return 5, nil
}
