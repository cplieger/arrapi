// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors
//
// Modified by cplieger in 2026: ported to Go from Sonarr (commit 03f822c7) and
// Radarr (commit 33b361f3): QualityParser.cs, ReleaseGroupParser.cs,
// FileExtensions.cs and Radarr's Parser.cs, listed in THIRD_PARTY_NOTICES.md.

package upstream

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
	"github.com/cplieger/arrapi/v4/releasename/internal/table"
)

// Parse reads a video string or a subtitle name with the episode grammar for
// releasename.Episode and the movie grammar for releasename.Movie; any other
// Kind reads as nothing. It reads at most releasename.MaxNameLen bytes of the
// name as given: a caller holding a path passes its base name. The source is a
// raw HD token's, else the source pattern's last label, else, in order, BluRay
// for a BD or UHD remux, the anime patterns, a "bluray" resolution token and
// the other source pattern's first label.
func Parse(name string, k releasename.Kind) releasename.Parsed {
	var t *kindTables
	switch k {
	case releasename.Episode:
		t = &tables().episode
	case releasename.Movie:
		t = &tables().movie
	default:
		return releasename.Parsed{}
	}
	name = clamp(name)
	// Source, cut and service read '_' as a space, as upstream's quality
	// parser does; the group reads the name as written, since upstream's
	// group lists spell underscores (Koten_Gars).
	spaced := strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	group, leading := t.group(name)
	p := releasename.Parsed{
		Source: t.source(spaced), Group: group, Resolution: t.resolution(spaced),
		Revision: t.revision(spaced, name), Codec: t.codec(spaced), Remux: t.remux.MatchString(spaced),
	}
	for _, e := range tables().editions(spaced, groupSpan(spaced, group, leading)) {
		p.Cut |= table.CutOf(e)
	}
	p.Service = t.service(spaced, p.Group, p.Source)
	return p
}

// byteRange is the bytes [lo, hi) of a string.
type byteRange struct{ lo, hi int }

// groupSpan is the bytes the release group takes in s, so that an edition
// word in it (x264-UNCUT, [Uncut]) sets no cut: the anime subgroup's first
// bracketed spelling, which the website prefix the reader strips cannot hold,
// else the group's last spelling. It is empty at len(s) when s holds no
// group.
func groupSpan(s, group string, leading bool) byteRange {
	g := strings.ReplaceAll(group, "_", " ")
	i := strings.LastIndex(s, g)
	if leading {
		if i = strings.Index(s, "["+g+"]"); i >= 0 {
			i++
		}
	}
	if group == "" || i < 0 {
		return byteRange{len(s), len(s)}
	}
	return byteRange{i, i + len(g)}
}

func clamp(name string) string {
	if len(name) <= releasename.MaxNameLen {
		return name
	}
	end := releasename.MaxNameLen
	for end > 0 && !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end]
}

// parseTables is every generated entry compiled once, per kind.
type parseTables struct {
	edition        *netregex.Regexp
	episode, movie kindTables
}

// kindTables is one kind's grammar, under the ids the manifest gives them
// with this kind's suffix.
type kindTables struct {
	sourceAll, sourceOther, animeBluray, animeWebDL, remux, rawHD *netregex.Regexp
	invalid, anime, exceptionExact, exception, extension          *netregex.Regexp
	heightRe, heightAlt, codecRe, mpeg2                           *netregex.Regexp
	version, proper, repack, real                                 *netregex.Regexp
	release                                                       *groupPort
	clean, website, torrent                                       table.Replacer
	sourceAt, otherAt                                             []releasename.Source // by group index, SourceUnknown for a group that names none
	extensions                                                    map[string]bool
	formats                                                       []format
	families                                                      []family
	// exactFirst is the movie grammar's order: ExceptionReleaseGroupRegexExact
	// before ExceptionReleaseGroupRegex; the episode grammar asks them the
	// other way round.
	exactFirst bool
}

// format is one streaming custom format: this kind's file of it, else the
// other kind's.
type format struct {
	label string
	specs []spec
}

// family is one codec family format: its title pattern alone.
type family struct {
	p     *netregex.Regexp
	codec releasename.Codec
}

type spec struct {
	p                *netregex.Regexp
	kind             string
	sources          []releasename.Source
	negate, required bool
}

var tables = sync.OnceValue(func() *parseTables {
	byID := map[string]*table.Symbol{}
	for i := range symbolTable {
		byID[symbolTable[i].ID] = &symbolTable[i]
	}
	t := &parseTables{edition: mustCompile(byID, "edition/movie")}
	t.episode = newKindTables(byID, releasename.Episode, false)
	t.movie = newKindTables(byID, releasename.Movie, true)
	return t
})

func newKindTables(byID map[string]*table.Symbol, k releasename.Kind, exactFirst bool) kindTables {
	suffix := table.KindSuffix[k]
	p := func(id string) *netregex.Regexp { return mustCompile(byID, id+"/"+suffix) }
	r := func(id string) table.Replacer {
		return table.Replacer{Re: p(id), With: byID[id+"/"+suffix].Replacement}
	}
	t := kindTables{
		sourceAll: p("source"), sourceOther: p("source-other"), animeBluray: p("anime-bluray"),
		animeWebDL: p("anime-webdl"), remux: p("remux"), rawHD: p("rawhd"),
		release: mustPort(byID, "group/release/"+suffix), invalid: p("group/invalid"), anime: p("group/anime"),
		exceptionExact: p("group/exception-exact"), exception: p("group/exception"),
		clean: r("group/clean"), website: r("prefix/website"), torrent: r("suffix/torrent"),
		extension: p("extension/pattern"), extensions: map[string]bool{}, exactFirst: exactFirst,
		heightRe: p("resolution"), heightAlt: p("resolution-alt"), codecRe: p("codec"), mpeg2: p("mpeg2"),
		version: p("version"), proper: p("proper"), repack: p("repack"), real: p("real"),
	}
	t.sourceAt = sourcesAt(t.sourceAll, byID["source/"+suffix].Groups)
	t.otherAt = sourcesAt(t.sourceOther, byID["source-other/"+suffix].Groups)
	for _, id := range []string{"extension/media/", "extension/usenet/"} {
		for _, ext := range byID[id+suffix].Values {
			t.extensions[ext] = true
		}
	}
	t.formats, t.families = newFormats(formatTable, k)
	return t
}

// mustCompile panics on a generated entry missing, holding no pattern or
// not compiling; the tests that load the tables rule each out.
func mustCompile(byID map[string]*table.Symbol, id string) *netregex.Regexp {
	e, ok := byID[id]
	if !ok || e.Pattern == "" {
		panic("upstream: no generated pattern " + id)
	}
	re, err := e.Compile()
	if err != nil {
		panic("upstream: " + id + ": " + err.Error())
	}
	return re
}

// mustPort panics on a generated entry missing or naming no hand port by
// the hash of the upstream text it was written from.
func mustPort(byID map[string]*table.Symbol, id string) *groupPort {
	e, ok := byID[id]
	if !ok || ports[e.Ported] == nil {
		panic("upstream: no hand port for " + id)
	}
	return ports[e.Ported]
}

// sourcesAt lays groups out by re's group index.
func sourcesAt(re *netregex.Regexp, groups map[string]releasename.Source) []releasename.Source {
	names := re.SubexpNames()
	at := make([]releasename.Source, len(names))
	for i, n := range names {
		at[i] = groups[n]
	}
	return at
}

// newFormats compiles this kind's file of each format of rows, else the
// other kind's: the streaming formats, then the codec families, whose one
// title spec is the family.
func newFormats(rows []table.Format, k releasename.Kind) ([]format, []family) {
	var ids []string
	files := map[string]*table.Format{}
	for i := range rows {
		f := &rows[i]
		if _, seen := files[f.ID]; !seen {
			ids = append(ids, f.ID)
		}
		if files[f.ID] == nil || f.Kind == k {
			files[f.ID] = f
		}
	}
	var formats []format
	var families []family
	for _, id := range ids {
		f := files[id]
		if f.Codec == 0 {
			formats = append(formats, compileFormat(f))
			continue
		}
		if len(f.Specs) != 1 {
			panic("upstream: codec family " + f.ID + " is not one title spec")
		}
		re, err := f.Specs[0].Compile()
		if err != nil {
			panic("upstream: codec family " + f.ID + ": " + err.Error())
		}
		families = append(families, family{p: re, codec: f.Codec})
	}
	return formats, families
}

func compileFormat(f *table.Format) format {
	cf := format{label: f.Label}
	for i := range f.Specs {
		s := &f.Specs[i]
		c := spec{kind: s.Kind, sources: s.Sources, negate: s.Negate, required: s.Required}
		if s.Kind != table.SpecSource {
			var err error
			if c.p, err = s.Compile(); err != nil {
				panic("upstream: " + f.ID + " " + table.KindSuffix[f.Kind] + ": " + err.Error())
			}
		}
		cf.specs = append(cf.specs, c)
	}
	return cf
}

// editions are the movie grammar's EditionRegex matches in s from its second
// rune, read on each side of skip apart, so no match takes in a word of skip.
// With skip empty, the first is upstream's ParseEdition on a name on one line
// (ReportEditionRegex puts ^.+? before EditionRegex); the cut reads them all,
// since a presentation word (IMAX, Remastered) can come before a cut label.
func (t *parseTables) editions(s string, skip byteRange) []string {
	_, w := utf8.DecodeRuneInString(s)
	return append(t.editionsFrom(s[:skip.lo], w), t.editionsFrom(s[skip.hi:], 0)...)
}

func (t *parseTables) editionsFrom(s string, at int) []string {
	if at >= len(s) {
		return nil
	}
	var out []string
	for _, m := range t.edition.FindAll(s, at) {
		e, _ := table.Group(t.edition, s, m, "edition")
		out = append(out, strings.ReplaceAll(e, ".", " "))
	}
	return out
}

// source is upstream's ParseQualityName reduced to the source a name states:
// the steps reading resolution, codec or extension only guess one, so they
// leave SourceUnknown, and the German remux pattern is not imported. Raw HD
// is read before the movie grammar's unimported BR-DISK, which would make it
// a disc, and the joined BDRemux, which SourceRegex misses, states BluRay.
func (t *kindTables) source(s string) releasename.Source {
	if t.rawHD.MatchString(s) {
		return releasename.RawHD
	}
	if all := t.sourceAll.FindAll(s, 0); len(all) > 0 {
		if src := groupSource(all[len(all)-1], t.sourceAt); src != releasename.SourceUnknown {
			return src
		}
	}
	switch {
	case t.discRemux(s):
		return releasename.BluRay
	case t.animeBluray.MatchString(s):
		return releasename.BluRay
	case t.animeWebDL.MatchString(s):
		return releasename.WebDL
	}
	lower := strings.ToLower(s)
	for _, r := range []string{"bluray720p", "bluray1080p", "bluray2160p"} {
		if strings.Contains(lower, r) {
			return releasename.BluRay
		}
	}
	if m := t.sourceOther.Find(s, 0); m != nil {
		return groupSource(m, t.otherAt)
	}
	return releasename.SourceUnknown
}

// groupSource is the Source of the first group of m that took part and
// names one.
func groupSource(m []int, at []releasename.Source) releasename.Source {
	for i, src := range at {
		if src != releasename.SourceUnknown && m[2*i] >= 0 {
			return src
		}
	}
	return releasename.SourceUnknown
}

// group is upstream's ParseReleaseGroup without PreSubstitutionRegex, which
// is not imported.
func (t *kindTables) group(s string) (g string, leading bool) {
	s = strings.TrimSpace(s)
	s = t.removeExtension(s)
	s = t.website.Replace(s)
	s = t.torrent.Replace(s)
	if m := t.anime.Find(s, 0); m != nil {
		g, _ = table.Group(t.anime, s, m, "subgroup")
		return g, true
	}
	s = t.clean.Replace(s)
	exceptions := []*netregex.Regexp{t.exception, t.exceptionExact}
	if t.exactFirst {
		exceptions[0], exceptions[1] = exceptions[1], exceptions[0]
	}
	for _, p := range exceptions {
		if all := p.FindAll(s, 0); len(all) > 0 {
			g, _ = table.Group(p, s, all[len(all)-1], "releasegroup")
			return g, false
		}
	}
	all := t.release.findAll(s)
	if len(all) == 0 {
		return "", false
	}
	g, _ = portGroup(s, all[len(all)-1], "releasegroup")
	// int.TryParse: a group that is an Int32 is a number, not a group.
	if _, err := strconv.ParseInt(g, 10, 32); err == nil || t.invalid.MatchString(g) {
		return "", false
	}
	return g, false
}

// removeExtension is FileExtensions.RemoveFileExtension: the last
// extension goes only when it is a media or usenet one.
func (t *kindTables) removeExtension(s string) string {
	m := t.extension.Find(s, 0)
	if len(m) < 2 || !t.extensions[strings.ToLower(s[m[0]:m[1]])] {
		return s
	}
	return s[:m[0]] + s[m[1]:]
}

// service is the label of the streaming formats that hold, with upstream's
// rule per specification kind: none required fails, and not all fail.
func (t *kindTables) service(s, group string, src releasename.Source) string {
	label := ""
	for i := range t.formats {
		f := &t.formats[i]
		if !f.holds(s, group, src) {
			continue
		}
		if label != "" && label != f.label {
			return ""
		}
		label = f.label
	}
	return label
}

func (f *format) holds(s, group string, src releasename.Source) bool {
	type tally struct{ any, requiredFailed bool }
	kinds := map[string]*tally{}
	for i := range f.specs {
		sp := &f.specs[i]
		k := kinds[sp.kind]
		if k == nil {
			k = &tally{}
			kinds[sp.kind] = k
		}
		ok := sp.satisfied(s, group, src) != sp.negate
		k.any = k.any || ok
		k.requiredFailed = k.requiredFailed || sp.required && !ok
	}
	for _, k := range kinds {
		if !k.any || k.requiredFailed {
			return false
		}
	}
	return true
}

func (sp *spec) satisfied(s, group string, src releasename.Source) bool {
	switch sp.kind {
	case table.SpecSource:
		return slices.Contains(sp.sources, src)
	case table.SpecGroup:
		return group != "" && sp.p.MatchString(group)
	}
	return sp.p.MatchString(s)
}

// discRemux reports a remux token spelled with BD or UHD (BDRemux, UHD-Remux).
func (t *kindTables) discRemux(s string) bool {
	for _, m := range t.remux.FindAll(s, 0) {
		r, _ := table.Group(t.remux, s, m, "remux")
		if r = strings.ToUpper(r); strings.HasPrefix(r, "BD") || strings.HasPrefix(r, "UHD") {
			return true
		}
	}
	return false
}

// heights are the resolution pattern's groups by the height each stands for;
// spelled are the spellings of a group that state their own height; the rest
// are the fallback arms' spellings, each in its arm's order.
var (
	heights = map[string]releasename.Resolution{
		"R360p": releasename.R360p, "R480p": releasename.R480p, "R540p": releasename.R540p, "R576p": releasename.R576p,
		"R720p": releasename.R720p, "R1080p": releasename.R1080p, "R2160p": releasename.R2160p,
	}
	spelled      = map[string]releasename.Resolution{"960p": releasename.R960p, "1440p": releasename.R1440p}
	animeHeights = []releasename.Resolution{releasename.R480p, releasename.R1080p, releasename.R2160p, releasename.R720p}
	dimensions   = []struct {
		text string
		h    releasename.Resolution
	}{{"848x480", releasename.R480p}, {"640x480", releasename.R480p}, {"1280x720", releasename.R720p}, {"1920x1080", releasename.R1080p}, {"3840x2160", releasename.R2160p}}
	blurayHeights = []releasename.Resolution{releasename.R720p, releasename.R1080p, releasename.R2160p}
)

// resolution is the height s spells, by upstream's arms that read it from the
// name in upstream's order, each read on its own rather than behind
// upstream's source branches, which assemble a quality from defaults.
func (t *kindTables) resolution(s string) releasename.Resolution {
	if h := t.patternHeight(s); h != 0 {
		return h
	}
	if t.heightAlt.MatchString(s) {
		return releasename.R2160p
	}
	return t.spelledHeight(s)
}

func (t *kindTables) patternHeight(s string) releasename.Resolution {
	m := t.heightRe.Find(s, 0)
	if m == nil {
		return 0
	}
	for name, h := range heights {
		if g, ok := table.Group(t.heightRe, s, m, name); ok {
			if own, ok := spelled[strings.ToLower(g)]; ok {
				return own
			}
			return h
		}
	}
	return 0
}

func (t *kindTables) spelledHeight(s string) releasename.Resolution {
	lower := strings.ToLower(s)
	if t.animeBluray.MatchString(s) || t.animeWebDL.MatchString(s) {
		// A bare bd1080 is a tag only with no letter or digit of any script
		// beside it, after its optional p: BD1080AF is a checksum.
		for _, h := range animeHeights {
			if n := strconv.Itoa(int(h)); spells(lower, n+"p", false, unicode.IsDigit) || h != releasename.R480p && spells(lower, "bd"+n, true, alnum) {
				return h
			}
		}
	}
	for _, d := range dimensions {
		if spells(lower, d.text, true, unicode.IsDigit) {
			return d.h
		}
	}
	for _, h := range blurayHeights {
		if spells(lower, "bluray"+strconv.Itoa(int(h))+"p", false, unicode.IsDigit) {
			return h
		}
	}
	return 0
}

func spells(s, tok string, p bool, joins func(rune) bool) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], tok)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(tok)
		if p && end < len(s) && s[end] == 'p' {
			end++
		}
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[end:])
		if !joins(before) && !joins(after) {
			return true
		}
		i = start + 1
	}
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// revision reads the revision tokens: the version pattern's first match, a
// version upstream reads only in an ASCII digit (Convert.ToInt32 throws on
// another), and REAL on the name as given, as upstream counts it.
func (t *kindTables) revision(s, name string) releasename.Revision {
	var r releasename.Revision
	if m := t.version.Find(s, 0); m != nil {
		if v, _ := table.Group(t.version, s, m, "version"); len(v) == 1 && isDigit(v[0]) {
			r.Version, r.HasVersion = v[0]-'0', true
		}
	}
	r.Proper, r.Repack = t.proper.MatchString(s), t.repack.MatchString(s)
	r.Real = uint8(min(len(t.real.FindAll(name, 0)), 255))
	return r
}

// codecGroups are the codec pattern's groups by the family each names.
var codecGroups = map[string]releasename.Codec{
	"x264": releasename.CodecH264, "h264": releasename.CodecH264,
	"xvidhd": releasename.CodecXviD, "xvid": releasename.CodecXviD, "divx": releasename.CodecDivX,
}

func (t *kindTables) codec(s string) releasename.Codec {
	var c releasename.Codec
	for _, m := range t.codecRe.FindAll(s, 0) {
		for name, bit := range codecGroups {
			if _, ok := table.Group(t.codecRe, s, m, name); ok {
				c |= bit
			}
		}
	}
	if t.mpeg2.MatchString(s) {
		c |= releasename.CodecMPEG2
	}
	for i := range t.families {
		if t.families[i].p.MatchString(s) {
			c |= t.families[i].codec
		}
	}
	return c
}
