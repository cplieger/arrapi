// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"slices"
	"strings"
	"unicode"

	"github.com/dlclark/regexp2/v2"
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
					tok.Form, tok.Marker = form(t, m, gc.capture, c.RuneIndex, c.RuneIndex+c.RuneLength)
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

// form reads how the number at runes [i, j) of match m is written, and its
// marker span, from the tail of its lead: the match's runes after its last
// reported capture that ends at or before i (or after the match start).
func form(t text, m match, c Capture, i, j int) (Form, Span) {
	lo, season := leadStart(m, i, j)
	rs := t.runes
	l, w := tailWord(rs, lo, i)
	word := strings.ToLower(string(rs[l:w]))
	if w < i {
		if f, ok := symbolForm(rs[w]); ok {
			return f, t.span(w, j)
		}
	} else if f, ok := prefixForm(word, c); ok {
		if f == FormX && l == lo && season.RuneLength > 0 {
			return f, t.span(season.RuneIndex, j)
		}
		return f, t.span(l, j)
	}
	if slices.Contains(wordMarkers, word) {
		return FormWord, t.span(l, j)
	}
	return separatorForm(rs, lo, i), t.span(i, j)
}

// leadStart is where the lead of the number at runes [i, j) of m starts: the
// end of m's last reported capture that ends at or before i, or m's start.
// season is that capture when it is a season.
func leadStart(m match, i, j int) (lo int, season regexp2.Capture) {
	lo = m.m.RuneIndex
	for _, gc := range groupCaptures {
		for _, k := range captures(m, gc.name) {
			end := k.RuneIndex + k.RuneLength
			if end > i || end <= lo || k.RuneIndex == i && end == j {
				continue
			}
			lo, season = end, regexp2.Capture{}
			if gc.capture == CaptureSeason {
				season = k
			}
		}
	}
	return lo, season
}

// tailWord is the letters [l, w) that end runes [lo, i), before at most one
// non-word rune, the one separator the rules allow after a marker word.
func tailWord(rs []rune, lo, i int) (l, w int) {
	w = i
	if w > lo && !unicode.IsLetter(rs[w-1]) && !unicode.IsDigit(rs[w-1]) {
		w--
	}
	l = w
	for l > lo && unicode.IsLetter(rs[l-1]) {
		l--
	}
	return l, w
}

// prefixForm is the form after a letter prefix that abuts the number.
func prefixForm(word string, c Capture) (Form, bool) {
	switch {
	case word == "s" && c == CaptureSeason:
		return FormSPrefix, true
	case word == "e", word == "ep", word == "ee":
		return FormEPrefix, true
	case word == "x":
		return FormX, true
	}
	return 0, false
}

// symbolForm is the form after a symbol that abuts the number.
func symbolForm(r rune) (Form, bool) {
	switch r {
	case '[':
		return FormBracket, true
	case '#':
		return FormHash, true
	case '~':
		return FormTilde, true
	}
	return 0, false
}

// separatorForm is the form of a number after no marker, from the
// separators right before it.
func separatorForm(rs []rune, lo, i int) Form {
	k := i
	for k > lo && isSeparator(rs[k-1]) {
		k--
	}
	switch {
	case k < i && slices.Contains(rs[k:i], '-'):
		return FormDash
	case i == 0 || k < i:
		return FormBare
	}
	return FormOther
}

// isSeparator is one of the separators the rules allow between words.
func isSeparator(r rune) bool { return strings.ContainsRune("-._ ", r) }

// containsIgnoreCase is Sonarr's ContainsIgnoreCase (IndexOf with
// InvariantCultureIgnoreCase) for a lower-case ASCII needle, answered with an
// ASCII case-insensitive search. Sonarr's recorded answers (TestCultureTable)
// show that search gives ICU's answer when every rune of t is printable ASCII
// or in cultureRanges and no match touches any other rune; other text refuses
// the name.
func containsIgnoreCase(t text, needle string) (bool, error) {
	s := t.String()
	for _, r := range s {
		if !printable(r) && !inRanges(cultureRanges, r) {
			return false, errRune
		}
	}
	lower := asciiLower(s)
	found := false
	for at := 0; at < len(lower); {
		i := strings.Index(lower[at:], needle)
		if i < 0 {
			break
		}
		i, j := at+i, at+i+len(needle)
		if i > 0 && !printable(rune(lower[i-1])) || j < len(lower) && !printable(rune(lower[j])) {
			return false, errRune
		}
		found, at = true, i+1
	}
	return found, nil
}

// printable reports a printable ASCII rune.
func printable(r rune) bool { return r >= 0x20 && r <= 0x7E }

// asciiLower lower-cases the ASCII letters of s and keeps every other byte.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
