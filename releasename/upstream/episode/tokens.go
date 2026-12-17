// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2/v2"
	"golang.org/x/text/unicode/norm"
)

// captures is Groups[name].Captures; none for a group the pattern lacks.
func captures(m match, name string) []regexp2.Capture {
	if g := m.group(name); g != nil {
		return g.Captures
	}
	return nil
}

// success is Groups[name].Success.
func success(m match, name string) bool { return len(captures(m, name)) > 0 }

// groupString is Groups[name].Value: the last capture, or "".
func groupString(m match, name string) string {
	cs := captures(m, name)
	if len(cs) == 0 {
		return ""
	}
	return cs[len(cs)-1].String()
}

// groupText is Groups[name].Value as working text, origins kept; absent for
// a group that did not match.
func groupText(t text, m match, name string) text {
	cs := captures(m, name)
	if len(cs) == 0 {
		return absent
	}
	c := cs[len(cs)-1]
	return t.slice(c.RuneIndex, c.RuneIndex+c.RuneLength)
}

// endIndex is Sonarr's Group.EndIndex(): Index plus Length of the last
// capture, 0 for a group that did not match.
func endIndex(m match, name string) int {
	cs := captures(m, name)
	if len(cs) == 0 {
		return 0
	}
	return cs[len(cs)-1].RuneIndex + cs[len(cs)-1].RuneLength
}

func distinct(xs []int) int {
	seen := map[int]bool{}
	for _, x := range xs {
		seen[x] = true
	}
	return len(seen)
}

func textOf(t text) Text {
	return Text{Value: t.String(), Span: t.span(0, t.len())}
}

// tokens lists every reported capture of every match, match by match, in the
// order groupCaptures names the groups.
func (v *v4Rules) tokens(t text, ms []match) []Token {
	var out []Token
	for _, m := range ms {
		for _, gc := range groupCaptures {
			for _, c := range captures(m, gc.name) {
				tok := Token{
					Capture: gc.capture,
					Raw:     c.String(),
					Span:    t.span(c.RuneIndex, c.RuneIndex+c.RuneLength),
				}
				if gc.number {
					tok.Number = v.number(gc.capture, tok.Raw)
					tok.Form, tok.Marker = form(t, gc.capture, c.RuneIndex, c.RuneIndex+c.RuneLength)
				}
				out = append(out, tok)
			}
		}
	}
	return out
}

// number is how the decode reads one numeric capture: ParseNumber for an
// episode, ParseDecimal for an absolute number, int.TryParse for the rest.
func (v *v4Rules) number(c Capture, raw string) Number {
	switch c {
	case CaptureEpisode:
		n, err := v.parseNumber(raw)
		return Number{Int: n, OK: err == nil}
	case CaptureAbsolute:
		d, err := parseDecimal(raw)
		switch {
		case err != nil:
			return Number{}
		case d.integral():
			return Number{Int: d.int(), OK: true}
		}
		return Number{Decimal: raw, OK: true}
	}
	n, ok := tryParseInt32(raw)
	return Number{Int: n, OK: ok}
}

// wordMarkers are the words the sets' rules read a number after, as in
// Season 2, Part One, Se.01 afl.05, Cap.102 or 1 of 6.
var wordMarkers = []string{
	"season", "saison", "series", "stagione", "sezon", "temporada",
	"episode", "episodio", "ep", "part", "vol", "se", "afl", "cap", "of",
}

// form reads how the number at runes [i, j) is written, and the marker span
// from its prefix to its end.
func form(t text, c Capture, i, j int) (Form, Span) {
	if f, start, ok := prefixForm(t.runes, c, i); ok {
		return f, t.span(start, j)
	}
	rs := t.runes
	k := i
	for k > 0 && strings.ContainsRune("-._ ", rs[k-1]) {
		k--
	}
	w := k
	for w > 0 && unicode.IsLetter(rs[w-1]) {
		w--
	}
	switch {
	case w < k && slices.Contains(wordMarkers, strings.ToLower(string(rs[w:k]))):
		return FormWord, t.span(w, j)
	case k < i && slices.Contains(rs[k:i], '-'):
		return FormDash, t.span(i, j)
	case i == 0 || k < i:
		return FormBare, t.span(i, j)
	}
	return FormOther, t.span(i, j)
}

// prefixForm reads a one- or two-rune prefix right before the number at i.
func prefixForm(rs []rune, c Capture, i int) (Form, int, bool) {
	at := func(k int) rune {
		if k < 0 || k >= len(rs) {
			return 0
		}
		return unicode.ToLower(rs[k])
	}
	switch p := at(i - 1); {
	case p == 's' && c == CaptureSeason:
		return FormSPrefix, i - 1, true
	case p == 'p' && at(i-2) == 'e':
		return FormEPrefix, i - 2, true
	case p == 'e':
		return FormEPrefix, i - 1, true
	case p == 'x' && unicode.IsDigit(at(i-2)):
		k := i - 2
		for k > 0 && unicode.IsDigit(rs[k-1]) {
			k--
		}
		return FormX, k, true
	case p == '[':
		return FormBracket, i - 1, true
	case p == '#':
		return FormHash, i - 1, true
	case p == '~':
		return FormTilde, i - 1, true
	}
	return 0, 0, false
}

// containsIgnoreCase is Sonarr's ContainsIgnoreCase (IndexOf with
// InvariantCultureIgnoreCase) for a lower-case ASCII needle. Under ICU that
// compare ignores control and format characters, matches compatibility forms
// of a letter and does not end a match inside a letter a combining mark
// follows. The answer is the plain case-insensitive one only when it agrees
// with a compare that drops those characters and folds those forms, and no
// match in either text is followed by a mark; otherwise it refuses the name.
func containsIgnoreCase(t text, needle string) (bool, error) {
	plain := strings.ToLower(t.String())
	folded := strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf) {
			return -1
		}
		return r
	}, norm.NFKC.String(t.String())))
	lenient := strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) {
			return -1
		}
		return r
	}, folded)
	found := strings.Contains(plain, needle)
	if found != strings.Contains(lenient, needle) || endsBeforeMark(plain, needle) || endsBeforeMark(folded, needle) {
		return false, errRune
	}
	return found, nil
}

// endsBeforeMark reports whether a match of needle in s is followed by a
// combining mark.
func endsBeforeMark(s, needle string) bool {
	for at := 0; ; {
		i := strings.Index(s[at:], needle)
		if i < 0 {
			return false
		}
		at += i + len(needle)
		if r, _ := utf8.DecodeRuneInString(s[at:]); unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) {
			return true
		}
	}
}
