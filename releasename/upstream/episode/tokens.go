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

// markerWords maps each letter run the sets' report rules write before a
// number to the form it gives the number. In [ex]{1,2}, e{1,2} and x{1,2}
// runs the letter that abuts the number decides: 2xE05 is an E prefix, 2ex05
// and 2xx05 are the x form. s marks a season only.
var markerWords = map[string]Form{
	"s": FormSPrefix,
	"e": FormEPrefix, "ee": FormEPrefix, "xe": FormEPrefix, "ep": FormEPrefix,
	"x": FormX, "xx": FormX, "ex": FormX,
	"season": FormWord, "saison": FormWord, "series": FormWord, "stagione": FormWord, "temporada": FormWord,
	"episode": FormWord, "episodio": FormWord, "part": FormWord, "vol": FormWord,
	"se": FormWord, "afl": FormWord, "cap": FormWord, "of": FormWord,
}

// form reads how the number at runes [i, j) of match m is written, and its
// marker span, from its lead: the runes the rule matched after its last
// reported capture that ends at or before i (or after the match start). The
// marker is the lead's last token, one marker symbol or a letter run, with
// the filler after it.
func form(t text, m match, c Capture, i, j int) (Form, Span) {
	lo, season := leadStart(m, i, j)
	rs := t.runes
	k := i
	for k > lo && isFiller(rs[k-1]) {
		k--
	}
	if k > lo {
		if f, ok := symbolForm(rs[k-1]); ok {
			return f, t.span(k-1, j)
		}
	}
	l := k
	for l > lo && unicode.IsLetter(rs[l-1]) {
		l--
	}
	if f, ok := wordForm(strings.ToLower(string(rs[l:k])), c); ok {
		if f == FormX && l == lo && season.RuneLength > 0 {
			return f, t.span(season.RuneIndex, j)
		}
		return f, t.span(l, j)
	}
	return fillerForm(rs[k:i], i), t.span(i, j)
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

// isFiller is a rune the rules allow between a marker and its number (the
// separators, \W and \s): no letter, digit or marker symbol.
func isFiller(r rune) bool {
	_, symbol := symbolForm(r)
	return !symbol && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// wordForm is the form a letter-run marker gives a number of capture c.
func wordForm(word string, c Capture) (Form, bool) {
	f, ok := markerWords[word]
	return f, ok && (f != FormSPrefix || c == CaptureSeason)
}

// symbolForm is the form after a marker symbol.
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

// fillerForm is the form of a number at rune i whose lead ends in filler and
// no marker.
func fillerForm(filler []rune, i int) Form {
	switch {
	case slices.Contains(filler, '-'):
		return FormDash
	case i == 0 || len(filler) > 0:
		return FormBare
	}
	return FormOther
}

// containsIgnoreCase is Sonarr's ContainsIgnoreCase (IndexOf with
// InvariantCultureIgnoreCase) for a lower-case ASCII needle, answered with an
// ASCII case-insensitive search. Sonarr's recorded answers (TestCultureTable)
// show that search gives ICU's answer when every rune of t is printable ASCII
// or in cultureRanges, no mark starts a grapheme and no match touches any
// other rune; other text refuses the name.
func containsIgnoreCase(t text, needle string) (bool, error) {
	rs := t.runes
	for i, r := range rs {
		switch {
		case printable(r):
		case !inRanges(cultureRanges, r), loneMark(rs, i):
			return false, errRune
		}
	}
	lower := asciiLower(t.String())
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

// loneMark reports a mark at rs[i] that starts its own grapheme: at the start
// of the text or after a control (UAX #29 GB4, GB5). The recordings ask every
// mark where it joins the rune before it; Sonarr reads a combining s after a
// tab, U+000B, U+0085 or U+2028 as an s.
func loneMark(rs []rune, i int) bool {
	return unicode.In(rs[i], unicode.M, unicode.Other_Grapheme_Extend) &&
		(i == 0 || unicode.In(rs[i-1], unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp))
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
