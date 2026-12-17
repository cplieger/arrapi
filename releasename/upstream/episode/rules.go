// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"fmt"
	"strconv"
	"time"

	"github.com/dlclark/regexp2/v2"
)

const (
	ignoreCase       = regexp2.IgnoreCase
	ignoreWhitespace = regexp2.IgnorePatternWhitespace

	// matchTimeout bounds one engine call. regexp2 checks its clock about
	// every 100 ms, so a call can overrun it by that much.
	matchTimeout = 100 * time.Millisecond
)

// pattern is one Regex or RegexReplace constructor from a donor file.
type pattern struct {
	expr    string
	repl    string // the replacement template, when replace is set
	line    int    // donor line of the pattern literal
	opts    regexp2.RegexOptions
	replace bool
}

// table is one rule set's donor data, as the extraction test generates it.
type table struct {
	commit string

	preSubstitution []pattern
	reportTitle     []pattern
	rejectHashed    []pattern
	seasonFolder    []pattern

	reversedTitle, normalize, percent, fileExtension, simpleTitle      pattern
	websitePrefix, websitePostfix, sixDigitAirDate, cleanTorrentSuffix pattern
	cleanQualityBrackets, yearInTitle, requestInfo                     pattern

	qualityVersion, qualityRawHD, qualitySource, qualityResolution pattern
	qualityAltResolution, qualityCodec, qualityOtherSource         pattern
	qualityAnimeBluray, qualityAnimeWebDL                          pattern

	numbers         []string
	mediaExtensions []string
}

// regex is a compiled pattern with its parsed replacement template.
type regex struct {
	re   *regexp2.Regexp
	tmpl []piece
	line int
}

// piece is one part of a replacement template: literal text, or a group.
type piece struct {
	lit   []rune
	group int // the group number; -1 for a literal
}

func compile(p pattern) (*regex, error) {
	re, err := regexp2.Compile(p.expr, p.opts)
	if err != nil {
		return nil, fmt.Errorf("line %d: %w", p.line, err)
	}
	re.MatchTimeout = matchTimeout
	r := &regex{re: re, line: p.line}
	if p.replace {
		if r.tmpl, err = parseTemplate(re, p.repl); err != nil {
			return nil, fmt.Errorf("line %d: %w", p.line, err)
		}
	}
	return r, nil
}

func mustCompile(p pattern) *regex {
	r, err := compile(p)
	if err != nil {
		panic("episode: " + err.Error())
	}
	return r
}

func mustCompileAll(ps []pattern) []*regex {
	out := make([]*regex, len(ps))
	for i, p := range ps {
		out[i] = mustCompile(p)
	}
	return out
}

// parseTemplate reads a .NET replacement template that uses literal text,
// ${name}, $N and $$ only; the extraction test holds every donor template to
// that. A reference to a group the pattern lacks is an error, where .NET
// would copy the text literally, so no such template is ever run.
func parseTemplate(re *regexp2.Regexp, t string) ([]piece, error) {
	var out []piece
	var lit []rune
	flush := func() {
		if lit != nil {
			out = append(out, piece{lit: lit, group: -1})
			lit = nil
		}
	}
	rs := []rune(t)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '$' || i+1 == len(rs) {
			lit = append(lit, rs[i])
			continue
		}
		switch next := rs[i+1]; {
		case next == '$':
			lit = append(lit, '$')
			i++
		case next == '{':
			end := i + 2
			for end < len(rs) && rs[end] != '}' {
				end++
			}
			if end == len(rs) {
				return nil, fmt.Errorf("template %q: unclosed ${", t)
			}
			name := string(rs[i+2 : end])
			n := re.GroupNumberFromName(name)
			if n < 0 {
				return nil, fmt.Errorf("template %q: no group %q", t, name)
			}
			flush()
			out = append(out, piece{group: n})
			i = end
		case next >= '0' && next <= '9':
			// .NET takes the longest digit run that names a group.
			end, best := i+1, -1
			for j := i + 1; j < len(rs) && rs[j] >= '0' && rs[j] <= '9'; j++ {
				n, _ := strconv.Atoi(string(rs[i+1 : j+1]))
				if re.GroupNameFromNumber(n) != "" {
					end, best = j+1, n
				}
			}
			if best < 0 {
				return nil, fmt.Errorf("template %q: no group %c", t, next)
			}
			flush()
			out = append(out, piece{group: best})
			i = end - 1
		default:
			return nil, fmt.Errorf("template %q: unsupported $%c", t, next)
		}
	}
	flush()
	return out, nil
}
