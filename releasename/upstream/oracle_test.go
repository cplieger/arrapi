// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only AND MIT
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors
// SPDX-FileCopyrightText: 2021 TRaSH
//
// netregexCases holds excerpts of Sonarr's, Radarr's and TRaSH-Guides'
// patterns, listed in THIRD_PARTY_NOTICES.md.

package upstream

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
	"github.com/cplieger/arrapi/v4/releasename/internal/table"
	"github.com/dlclark/regexp2/v2"
)

// upstreamPattern is one row of testdata/upstream.json, which the generator
// writes.
type upstreamPattern struct {
	Pattern string   `json:"pattern"`
	Options []string `json:"options"`
}

func readJSON(t testing.TB, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func specKey(f *table.Format, i int) string {
	return f.ID + " " + table.KindSuffix[f.Kind] + " " + strconv.Itoa(i)
}

// oracleCase is one imported pattern, or the hand port, beside its upstream
// original under regexp2, which compiles .NET syntax with .NET semantics.
type oracleCase struct {
	re   *netregex.Regexp
	port *groupPort
	orig *regexp2.Regexp
	id   string
}

var oracleCases = sync.OnceValues(func() ([]oracleCase, error) {
	b, err := os.ReadFile("testdata/upstream.json")
	if err != nil {
		return nil, err
	}
	var upstream map[string]upstreamPattern
	if err := json.Unmarshal(b, &upstream); err != nil {
		return nil, err
	}
	var cases []oracleCase
	add := func(c oracleCase) error {
		o, ok := upstream[c.id]
		if !ok {
			return errors.New("testdata/upstream.json has no " + c.id)
		}
		re, err := regexp2.Compile(o.Pattern, dotnetOptions(o.Options))
		if err != nil {
			return err
		}
		c.orig = re
		cases = append(cases, c)
		return nil
	}
	for i := range symbolTable {
		e := &symbolTable[i]
		c := oracleCase{id: e.ID}
		switch {
		case e.Ported != "":
			c.port = ports[e.Ported]
		case e.Pattern != "":
			if c.re, err = e.Compile(); err != nil {
				return nil, err
			}
		default:
			continue
		}
		if err := add(c); err != nil {
			return nil, err
		}
	}
	for i := range formatTable {
		f := &formatTable[i]
		for i := range f.Specs {
			s := &f.Specs[i]
			if s.Kind == table.SpecSource {
				continue
			}
			re, err := s.Compile()
			if err != nil {
				return nil, err
			}
			if err := add(oracleCase{id: specKey(f, i), re: re}); err != nil {
				return nil, err
			}
		}
	}
	return cases, nil
})

func dotnetOptions(names []string) regexp2.RegexOptions {
	opts := regexp2.None
	for _, n := range names {
		switch n {
		case "IgnoreCase":
			opts |= regexp2.IgnoreCase
		case "IgnorePatternWhitespace":
			opts |= regexp2.IgnorePatternWhitespace
		}
	}
	return opts
}

// compare reports how the executor's answers for s differ from the
// original's (every match with its groups, IsMatch, and Replace as the group
// reader's removal), or "" when they agree.
func (c oracleCase) compare(t testing.TB, s string) string {
	var diffs []string
	if got, want := c.matches(s), c.dotnetMatches(t, s); got != want {
		diffs = append(diffs, "matches "+got+", want "+want)
	}
	if c.re == nil {
		return strings.Join(diffs, "; ")
	}
	ok, err := c.orig.MatchString(s)
	if err != nil {
		t.Fatalf("%s: regexp2: %v", c.id, err)
	}
	if c.re.MatchString(s) != ok {
		diffs = append(diffs, "IsMatch "+boolText(!ok))
	}
	want, err := c.orig.Replace(s, "", -1, -1)
	if err != nil {
		t.Fatalf("%s: regexp2: %v", c.id, err)
	}
	if got := newWorking(s).drop(c.re); got.s != want {
		diffs = append(diffs, "Replace "+strconv.Quote(got.s)+", want "+strconv.Quote(want))
	} else if !slices.Equal(got.from, c.dotnetKept(t, s)) {
		diffs = append(diffs, "Replace gives wrong byte origins")
	}
	return strings.Join(diffs, "; ")
}

func (c oracleCase) matches(s string) string {
	var all [][]int
	if c.port != nil {
		all = c.port.findAll(s)
	} else {
		all = c.re.FindAll(s, 0)
	}
	parts := make([]string, 0, len(all))
	for _, m := range all {
		parts = append(parts, c.describe(m))
	}
	return strings.Join(parts, " ")
}

func (c oracleCase) dotnetMatches(t testing.TB, s string) string {
	var parts []string
	m, err := c.orig.FindStringMatch(s)
	for m != nil && err == nil {
		parts = append(parts, c.describeDotnet(m))
		m, err = c.orig.FindNextMatch(m)
	}
	if err != nil {
		t.Fatalf("%s: regexp2: %v", c.id, err)
	}
	return strings.Join(parts, " ")
}

func boolText(b bool) string {
	if b {
		return "match"
	}
	return "no match"
}

// describe spells a match as its span and the span of every named group
// both sides have, so the two engines' answers compare as text.
func (c oracleCase) describe(m []int) string {
	var b strings.Builder
	b.WriteString(span(m[0], m[1]))
	for _, name := range c.groupNames() {
		i := slices.Index(groupNames, name)
		if c.re != nil {
			i = c.re.SubexpIndex(name)
		}
		if m[2*i] >= 0 {
			b.WriteString(" " + name + "=" + span(m[2*i], m[2*i+1]))
		}
	}
	return b.String()
}

func (c oracleCase) describeDotnet(m *regexp2.Match) string {
	var b strings.Builder
	i, n := m.ByteRange()
	b.WriteString(span(i, i+n))
	for _, name := range c.groupNames() {
		if g := m.GroupByName(name); g != nil && len(g.Captures) > 0 {
			i, n := g.ByteRange()
			b.WriteString(" " + name + "=" + span(i, i+n))
		}
	}
	return b.String()
}

func (c oracleCase) groupNames() []string {
	have := groupNames
	if c.re != nil {
		have = c.re.SubexpNames()
	}
	var names []string
	for _, n := range c.orig.GetGroupNames() {
		if n != "" && slices.Contains(have, n) {
			names = append(names, n)
		}
	}
	return names
}

func span(i, j int) string { return "[" + strconv.Itoa(i) + "," + strconv.Itoa(j) + ")" }

// dotnetKept is the bytes of s the original's matches leave, in order.
func (c oracleCase) dotnetKept(t testing.TB, s string) []int {
	var kept []int
	at := 0
	m, err := c.orig.FindStringMatch(s)
	for ; m != nil && err == nil; m, err = c.orig.FindNextMatch(m) {
		i, n := m.ByteRange()
		for ; at < i; at++ {
			kept = append(kept, at)
		}
		at = i + n
	}
	if err != nil {
		t.Fatalf("%s: regexp2: %v", c.id, err)
	}
	for ; at < len(s); at++ {
		kept = append(kept, at)
	}
	return kept
}

// oracleNames are names aimed at each pattern's edges: where a lookaround,
// a backtracking branch, a Unicode class or .NET's $ decides.
var oracleNames = []string{
	"Movie.2020.BD", "Movie.2020.BD.1080p", "Movie.2020.BD25", "Movie BD", "BD",
	"Show.S01E01.AMZN.WEB.Rip", "Show.S01E01.AMZN.WEB.RiPx", "Show.S01E01.AMZN.WEB.x264", "Show.S01E01.NF.WEB-", "Show.S01E01.DP WEB ri",
	"Show.S01E01.AMZN.WEB.", "Show.S01E01.ATVP.WEB-DL", "Show / WEB / x", "HDTV / WEB / x",
	"Movie.2020.DVD-R", "Movie.2020.DVD-r9", "Movie.2020.DVD-", "Movie.2020.DVD", "Movie.2020.DVD.x264", "Movie.2020.DVDRip", "Movie.2020.DVD-5",
	"Movie.Special.Cut", "Movie.Special.Cutting", "Movie.Final)Cut", "Movie.Extended.Special.Cutx", "Movie (Special Edition)",
	"Movie.Directors.Cut.Extended", "Movie.25th.Anniversary.Edition", "Movie.Ultimate.Rekall.Version.IMAX", "Movie.Open.Matte", "Movie.3in1",
	"Movie.Recut.Final.Cut", "Movie.Signaturex.Cut", "Movie.Theatrical.Cut.Uncut",
	"Show.S01E01.hbo.max.web-dl", "Show.S01E01.HBO.WEB-DL", "Show.S01E01.MAX.WEB-DL", "Show.S01E01.hbo-max.WEB-DL",
	"Movie.DTS-HD.MA.WEB-DL", "Movie.DTSHDMA.WEB-DL", "Movie.MA.WEB-DL", "Movie.YKW.1080p.WEB-DL",
	"Movie [iT] WEB-DL", "Movie [iT+]", "Movie iT]", "Movie +iT]", "iT]", "[iT", "[iT+",
	"Show.S01E01.iT.WEB-DL", "Show.S01E01.iTunes.WEBRip", "Show.S01E01.CNLP.WEB-DL", "Show.S01E01.Play.WEB-DL",
	"[SubGroup] Show - 01 [1080p]", "[ SubGroup] Show", "[Sub Group ] Show", "[a]b] Show", "[a] Show", "[] Show", "[x]",
	"www.Naruto-Kun.org - Show - 01", "[www.Naruto-Kun.org] Show - 01", "Naruto-Kun.org - Show", "www.example.com - Show - 01", "[ www.site.tv ] Show",
	"Show [Joy]", "Show (Joy)", "Show.Joy]", "Show [Joy] [Joy]", "Show [Joy][Joy]", "Show [-ZR-]", "Movie Tigole)", "Movie.[Anna]",
	"Movie.2020.1080p.BluRay.x264-GRP", "Movie.2020.1080p.BluRay.x264-GRP-PART", "Movie.2020-GRP.1080p", "Movie.2020.WEB-DL", "Movie.2020.x264-DTS-HD",
	"Movie.2020.x264-GRP-GRP", "Movie.2020.x264-GRÜP", "Movie.2020.x264-GRP-ES", "Movie.2020.x264-12", "Movie.2020.x264-tt1234567", "Movie.2020.x264-tmdb-123",
	"Movie.2020-1080p", "Movie.2020.x264 [GRP]", "Movie.2020.x264-GRP.mkv", "Movie.2020.x264-GRPx", "Movie-AsRequested", "Movie-GRP-postbot-xpost",
	"Show.S01E01-RP", "Show S01E01 Title-Obfuscated", "Movie.2020.x264-E.N.D", "Movie.2020.YTS.MX", "Movie.2020.KRaLiMaRKo",
	"Movie.2020.Raw-HD", "Movie.2020.RawHD.1080p", "Movie.2020.BD-Remux", "Movie.2020.Remux.1080p", "Movie.2020[Remux]",
	"Show bd1080", "Show (bd)", "Show [bd]", "Show.bd.", "Show [WEB] 1080p", "Show (WEB 1080p", "Movie.2020.HD.TV", "Movie.2020.SD-TV",
	"Movie.2020.x264.ext", "Movie.2020.x264.mp4", "Movie [rarbg]", "Movie.2020.R5", "Movie.2020.TS.x264", "Movie.2020.HDCAM", "Movie.2020.WP",
	"Movie.2020.WEB", "Movie.2020.web", "Movie.2020.1080p.Hybrid-WEB-x", "Movie.2020.WEB.2160p", "Movie.2020.WEB-DLMux",
	"Movie.2020.BD\n", "Movie BD\nx", "Movie.Special\nCut", "Movie.Special)Edition", "Movie [rarbg]\n.mkv", "Movie.2020.WEB\n",
	"www.ab--naruto-kun.com - Show - 01", "[www.ab--Naruto-Kun.org] Show", "www.naruto-kun.com.au - Show", "(www.x--naruto-kun.tv) Show",
	"Movie.2020.x264 [GRP]\n", "Movie.2020.x264-GRP\n", "Movie.2020.x264-GRP_", "Movie.2020.x264-GRP\u200d", "Movie.2020.x264-٢٠",
	"éAMZNé.1080p.WEB-DL", "Show.AMZNé.WEB-DL", "Show.\u0301AMZN.WEB-DL", "Show.AMZN\u0301.WEB-DL", "Show.\u200dAMZN.WEB-DL", "Show.ǅAMZN.WEB-DL",
	"Movie.2020.١٠٨٠p.BluRay", "Movie.2020.x264-١٢", "Show.S١E١.HDTV", "Movie\u00a0BluRay\u00a0x264-GRP", "Movie\u2003WEB\u2003DL", "Movie.HD\u3000TV",
	"Show.S01E01.ＡＭＺＮ.WEB-DL", "Movie.Ünrated.Cut", "Movie.Ultimate\u00a0Cut", "[ＳｕｂＧｒｏｕｐ] Show", "[\u00a0Sub] Show", " Show.AMZN.WEB-DL \n",
}

func goldenNames(t testing.TB) []string {
	var golden struct{ Names []string }
	readJSON(t, "testdata/golden/names.json", &golden)
	return append(slices.Clone(oracleNames), golden.Names...)
}

// oracleInputs is each name as given, and as the arrs feed their patterns:
// trimmed, and with '_' read as a space for the quality patterns.
func oracleInputs(name string) []string {
	out := []string{name}
	for _, s := range []string{strings.TrimSpace(name), strings.TrimSpace(strings.ReplaceAll(name, "_", " "))} {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func TestPatternsMatchOracle(t *testing.T) {
	cases, err := oracleCases()
	if err != nil {
		t.Fatal(err)
	}
	names := goldenNames(t)
	for _, c := range cases {
		t.Run(strings.ReplaceAll(c.id, "/", "-"), func(t *testing.T) {
			for _, name := range names {
				for _, s := range oracleInputs(name) {
					if diff := c.compare(t, s); diff != "" {
						t.Errorf("%q: %s", s, diff)
					}
				}
			}
		})
	}
}

// netregexCases are excerpts of the arrs' and TRaSH-Guides' patterns that
// hold netregex's lookarounds, named groups and case folding to regexp2 on
// the names the imported patterns meet; the patterns imported whole are
// TestPatternsMatchOracle's.
var netregexCases = []string{
	`\b((?<!hbo[ ._-])max)\b(?=[ ._-]web)`,
	`\[(?:ettv|rarbg)\]$`,
	`(?<=[._ \[])(?<g>(Joy|Anime Time)(?=\]|\)))`,
	`^(?:\[(?<sub>(?!\s).+?(?<!\s))\](?:_|-|\s|\.)?)`,
	`^(?:(?:\[|\()\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?<!Naruto-Kun\.)(?:[a-z]{2,6}\.[a-z]{2,6}|[a-z]{2,})\b(?:\s*(?:\]|\))|[ -]{2,})[ -]*`,
	`(Special|Final)(?=(.(Cut|Edition)))(?:.(Cut|Edition))?`,
	`(?<=\bS\d+\b).*\b(Extras)\b`,
}

func TestNetregexCasesMatchOracle(t *testing.T) {
	names := goldenNames(t)
	for _, src := range netregexCases {
		t.Run(src, func(t *testing.T) {
			re, err := netregex.Compile(src, netregex.Options{IgnoreCase: true})
			if err != nil {
				t.Fatal(err)
			}
			c := oracleCase{id: src, re: re, orig: regexp2.MustCompile(src, regexp2.IgnoreCase)}
			for _, name := range names {
				for _, s := range oracleInputs(name) {
					if diff := c.compare(t, s); diff != "" {
						t.Errorf("%q: %s", s, diff)
					}
				}
			}
		})
	}
}

// FuzzPatterns_oracle: on any valid UTF-8 name within MaxNameLen, every
// imported pattern and the hand port answer what regexp2 answers.
func FuzzPatterns_oracle(f *testing.F) {
	for _, n := range oracleNames {
		f.Add(n)
	}
	cases, err := oracleCases()
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if len(name) > releasename.MaxNameLen || !utf8.ValidString(name) {
			t.Skip()
		}
		for _, s := range oracleInputs(name) {
			for _, c := range cases {
				if diff := c.compare(t, s); diff != "" {
					t.Errorf("%s %q: %s", c.id, s, diff)
				}
			}
		}
	})
}
