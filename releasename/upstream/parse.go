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
	"cmp"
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
// for a BD or UHD remux, the anime patterns, a "bluray" resolution token, the
// other source pattern's first label and the spellings of own.go.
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
	spaced, kept := trimSpace(strings.ReplaceAll(name, "_", " "))
	group, at := t.group(name)
	ungrouped := mask(spaced, at.in(kept))
	p := releasename.Parsed{
		Source: cmp.Or(t.source(spaced), ownSource(ungrouped)), Group: group, Resolution: t.resolution(spaced),
		Revision: t.revision(spaced, name), Codec: t.codec(spaced), Remux: t.remux.MatchString(spaced) || ownRemux.MatchString(ungrouped),
	}
	for _, e := range tables().editions(spaced, at.in(kept)) {
		p.Cut |= table.CutOf(e)
	}
	p.Service = t.service(spaced, p.Group, p.Source)
	return p
}

// byteRange is the bytes [lo, hi) of a string.
type byteRange struct{ lo, hi int }

// in is r in window, a range of r's string, counted from window's start.
func (r byteRange) in(window byteRange) byteRange {
	at := func(i int) int { return min(max(i, window.lo), window.hi) - window.lo }
	return byteRange{at(r.lo), at(r.hi)}
}

// trimSpace is strings.TrimSpace, and the bytes of s it keeps.
func trimSpace(s string) (trimmed string, kept byteRange) {
	t := strings.TrimLeftFunc(s, unicode.IsSpace)
	lo := len(s) - len(t)
	t = strings.TrimRightFunc(t, unicode.IsSpace)
	return t, byteRange{lo, lo + len(t)}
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
	clean, website, torrent                                       *netregex.Regexp
	release                                                       *groupPort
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
	t := kindTables{
		sourceAll: p("source"), sourceOther: p("source-other"), animeBluray: p("anime-bluray"),
		animeWebDL: p("anime-webdl"), remux: p("remux"), rawHD: p("rawhd"),
		release: mustPort(byID, "group/release/"+suffix), invalid: p("group/invalid"), anime: p("group/anime"),
		exceptionExact: p("group/exception-exact"), exception: p("group/exception"),
		clean: p("group/clean"), website: p("prefix/website"), torrent: p("suffix/torrent"),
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
// rune, with each word character of skip read as '_', which no edition word
// holds: a word of skip joins no label, and a word boundary at skip's edges
// reads as in s. With no group, the first is upstream's ParseEdition on a name
// on one line (ReportEditionRegex puts ^.+? before EditionRegex); the cut
// reads them all, since a presentation word (IMAX, Remastered) can come
// before a cut label.
func (t *parseTables) editions(s string, skip byteRange) []string {
	s = mask(s, skip)
	_, w := utf8.DecodeRuneInString(s)
	all := t.edition.FindAll(s, w)
	out := make([]string, 0, len(all))
	for _, m := range all {
		e, _ := table.Group(t.edition, s, m, "edition")
		out = append(out, strings.ReplaceAll(e, ".", " "))
	}
	return out
}

// mask is s with each word character of skip written as '_'.
func mask(s string, skip byteRange) string {
	b := []byte(s)
	for i := skip.lo; i < skip.hi; {
		r, n := utf8.DecodeRune(b[i:])
		for j := i; j < i+n && netregex.IsWordChar(r); j++ {
			b[j] = '_'
		}
		i += n
	}
	return string(b)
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
	case t.animeWeb(s):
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

func (t *kindTables) animeWeb(s string) bool {
	return slices.ContainsFunc(t.animeWebDL.FindAll(s, 0), func(m []int) bool { return !opensTitle(s, m[1]) })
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
// is not imported, and the group's bytes in name: the empty range at its end
// when it has none.
func (t *kindTables) group(name string) (string, byteRange) {
	w := t.removeExtension(newWorking(name).trimSpace())
	w = w.drop(t.website).drop(t.torrent)
	if m := t.anime.Find(w.s, 0); m != nil {
		return w.capture(m, t.anime.SubexpIndex("subgroup"))
	}
	w = w.drop(t.clean)
	exceptions := []*netregex.Regexp{t.exception, t.exceptionExact}
	if t.exactFirst {
		exceptions[0], exceptions[1] = exceptions[1], exceptions[0]
	}
	for _, p := range exceptions {
		if all := p.FindAll(w.s, 0); len(all) > 0 {
			return w.capture(all[len(all)-1], p.SubexpIndex("releasegroup"))
		}
	}
	none := byteRange{len(name), len(name)}
	all := t.release.findAll(w.s)
	if len(all) == 0 {
		return "", none
	}
	g, at := w.capture(all[len(all)-1], slices.Index(groupNames, "releasegroup"))
	// int.TryParse: a group that is an Int32 is a number, not a group.
	if _, err := strconv.ParseInt(g, 10, 32); err == nil || t.invalid.MatchString(g) {
		return "", none
	}
	return g, at
}

// removeExtension is FileExtensions.RemoveFileExtension: the last
// extension goes only when it is a media or usenet one.
func (t *kindTables) removeExtension(w working) working {
	m := t.extension.Find(w.s, 0)
	if len(m) < 2 || !t.extensions[strings.ToLower(w.s[m[0]:m[1]])] {
		return w
	}
	return w.cut(byteRange{m[0], m[1]})
}

// working is the text the group reader works on, and for each of its bytes
// the byte of the name it came from. Every step only removes bytes: the
// generator refuses a cleanup whose replacement is not empty.
type working struct {
	s    string
	from []int
	end  int // the name's length
}

func newWorking(name string) working {
	from := make([]int, len(name))
	for i := range from {
		from[i] = i
	}
	return working{s: name, from: from, end: len(name)}
}

func (w working) trimSpace() working {
	s, kept := trimSpace(w.s)
	return working{s: s, from: w.from[kept.lo:kept.hi], end: w.end}
}

func (w working) cut(r byteRange) working {
	return working{s: w.s[:r.lo] + w.s[r.hi:], from: slices.Concat(w.from[:r.lo], w.from[r.hi:]), end: w.end}
}

// drop is Regex.Replace(s, ""): it removes every match of re, the last
// first, so each earlier match's offsets still hold.
func (w working) drop(re *netregex.Regexp) working {
	for _, m := range slices.Backward(re.FindAll(w.s, 0)) {
		w = w.cut(byteRange{m[0], m[1]})
	}
	return w
}

// capture is group i of m, a match in w.s: its text and the name's bytes
// from its first byte's to its last's, or the empty range at the name's end
// when the group took no part or holds no byte.
func (w working) capture(m []int, i int) (string, byteRange) {
	if i < 0 || m[2*i] < 0 || m[2*i] == m[2*i+1] {
		return "", byteRange{w.end, w.end}
	}
	lo, hi := m[2*i], m[2*i+1]
	return w.s[lo:hi], byteRange{w.from[lo], w.from[hi-1] + 1}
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
	if h := t.spelledHeight(s); h != 0 {
		return h
	}
	return frameHeight(s)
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
