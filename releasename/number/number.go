// Package number reads what a release or file name states about its season
// and episodes. It returns facts and judges nothing: whether a name with a
// season and no episode is a pack to take, or which show counts its episodes
// without seasons, is for the app to decide.
//
// The reading is this project's own. It knows no app's rules and holds none of
// Sonarr's or Radarr's patterns, so the package is licensed Apache-2.0.
//
// A name is read once into tokens, runs of ASCII letters and digits, and each
// fact comes from those tokens. Every notation is case-insensitive.
package number

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename"
)

// Numbers is what one name states. A fact the name does not state has its Has
// field false, so "not stated" and zero stay apart: season 0 is a season, and
// S01E00 is an episode.
type Numbers struct {
	// Spans are the episodes the name states under a season, ordered by
	// season and episode, none of them inside another: an S01E05 or 1x05, an
	// E05 or " - 05" after a season, and each range of them.
	Spans []Span
	// Loose is the first run of episodes a name without a marker states with no
	// season before it, such as "E01-E12" or "[01 ~ 12]"; its Season is 0.
	Loose Span
	// Absolute is the one episode a name without a marker states by a single
	// number, whatever season stands before it: the last " - 26", else the
	// first E05, EP05 or "Episode 5", else the last number between spaces. Its
	// Season is 0.
	Absolute Span
	// Between is an episode whose number is no whole one, such as a recap
	// "21.5" or a part "13.1": its First and Last are the 21 before it. It is
	// in no other field, for it is not episode 21. Its Season is the name's,
	// 0 when Season is not stated.
	Between Span
	// Season is the season of the first S01, a marker's included, else of
	// "Season 1", else of 1x05.
	Season Stated
	// Version is the v2 written at or right after an episode's number.
	Version Stated
	// Leading is a number of one to three digits the name begins with, in a
	// name that states no episode under a season: "6 - A Golden Crown.srt".
	Leading int
	// Marker is where the first S01E05 or 1x05 starts, -1 when there is none.
	// A marker with a number too large to read counts: such a name still
	// numbers its episodes, in a way that cannot be read.
	Marker int
	// Extra is what the file is, when its name says that it is no plain
	// episode. A number after such a word counts extras, so only a marker's
	// episode stays in Spans, and Absolute, Loose and Between are empty, except
	// for a [Special], which is an episode.
	Extra Extra

	HasLoose, HasAbsolute, HasBetween, HasLeading bool
	// Episode is whether the name states an episode at all, readable or not.
	Episode bool
}

// Pack reports whether the name states a season and no episode of it.
func (n *Numbers) Pack() bool {
	return n.Season.Has && !n.Episode && (n.Extra == Plain || n.Extra == Special)
}

// Has reports whether the name states this episode of this season.
func (n *Numbers) Has(season, episode int) bool {
	return slices.ContainsFunc(n.Spans, func(s Span) bool {
		return s.Season == season && s.First <= episode && episode <= s.Last
	})
}

// Span is a run of episodes; First and Last are equal for one episode.
type Span struct {
	Season, First, Last int
	// From and To are where it stands in the name, name[From:To]: a marker
	// whole ("S01E01-E13"), else the number or range with the E, EP or Episode
	// before it. A version after it is left out.
	From, To int
	// Marked is whether season and episode stand in one marker, as in S01E05,
	// "S01 E05" and 1x05, and not apart, as in "S2 - 05".
	Marked bool
}

// Stated is one number and where it stands, name[From:To].
type Stated struct {
	N, From, To int
	Has         bool
}

// markerRe reads S##E## inside one token, so a marker glued to its title
// ("TheOfficeS01E05") still reads: the digits after both letters delimit it,
// and an audio tag ("DTS5.1") or a word ("Edition") lacks one of them.
var markerRe = regexp.MustCompile(`(?i)s(\d+)e(\d+)`)

// maxRangeEpisode ends a range, so a year is none: "S01E01-1923" would span 1
// to 1923.
const maxRangeEpisode = 999

// A file suffix after a spaced number is at most three dotted tokens of up to
// six bytes, as in ".eng.forced.srt": a longer dotted tail is a title's words.
const (
	maxSuffixes  = 3
	maxSuffixLen = 6
)

// Read returns what name states, from its first [releasename.MaxNameLen] bytes.
// A caller that has a path passes its last element: a folder's numbers are not
// the file's. An underscore reads as a space.
func Read(name string) Numbers {
	if len(name) > releasename.MaxNameLen {
		name = strings.ToValidUTF8(name[:releasename.MaxNameLen], "")
	}
	r := read(strings.ReplaceAll(name, "_", " "))
	n := Numbers{Marker: -1, Extra: r.extra, Season: r.season(), Version: r.version}
	if r.extra != Plain && r.extra != Special {
		r.runs = slices.DeleteFunc(r.runs, func(u run) bool { return u.form != byMarker })
		r.half = nil
	}
	n.Spans, n.Episode = r.spans(), r.statesEpisode()
	if len(r.shapes) > 0 {
		n.Marker = r.shapes[0].at
	}
	n.Absolute, n.HasAbsolute = r.absolute()
	n.Loose, n.HasLoose = r.loose()
	if r.half != nil {
		n.Between, n.HasBetween = *r.half, true
	}
	n.Episode = n.Episode || n.HasAbsolute || n.HasLoose
	if len(n.Spans) == 0 {
		n.Leading, n.HasLeading = leading(name)
	}
	return n
}

// reading is what one name states, as read classifies it.
type reading struct {
	half    *Span
	shapes  []shape
	runs    []run
	stated  []statement
	version Stated
	extra   Extra
}

// shape is one marker-shaped token: an S##E## marker or a cross token.
type shape struct {
	season, episode string
	at, end         int
	cross, half     bool
}

// spans returns the episodes stated under a season: each run that states
// episodes, under its marker's season, else the latest season statement before
// it. A number with no season before it is in none.
func (r *reading) spans() []Span {
	var out []Span
	for _, s := range r.shapes {
		season, sErr := strconv.Atoi(s.season)
		episode, eErr := strconv.Atoi(s.episode)
		if sErr == nil && eErr == nil && !s.half {
			out = append(out, Span{Season: season, First: episode, Last: episode, From: s.at, To: s.end, Marked: true})
		}
	}
	for i := range r.runs {
		u := &r.runs[i]
		// Beside a marker, which numbers the name, a lone number is a tag or a
		// group's ("x264-E02") and bare digits a title's ("Part.1-2"), so only
		// a lettered run of numbers adds episodes.
		if len(r.shapes) > 0 && !u.listed && (len(u.nums) == 1 || !u.form.lettered()) {
			continue
		}
		if sp, ok := r.spanOf(u); ok {
			out = append(out, sp)
		}
	}
	return distinct(out)
}

// distinct orders spans and leaves out each one inside the one before it: a
// marker's episode opens its own range.
func distinct(spans []Span) []Span {
	slices.SortFunc(spans, func(a, b Span) int {
		return cmp.Or(a.Season-b.Season, a.First-b.First, b.Last-a.Last)
	})
	var kept []Span
	for _, s := range spans {
		if k := len(kept) - 1; k >= 0 && kept[k].Season == s.Season && s.Last <= kept[k].Last {
			continue
		}
		kept = append(kept, s)
	}
	return kept
}

// spanOf returns the episodes u states under a season.
func (r *reading) spanOf(u *run) (Span, bool) {
	season, seasoned := r.seasonOf(u)
	first, last, ok := u.episodes()
	// "S2 - OVA - 01" is the first OVA, not the season's first episode.
	if !u.states() || !seasoned || !ok || r.extra == Special && u.form != byMarker {
		return Span{}, false
	}
	return Span{Season: season, First: first, Last: last, From: u.from, To: u.to(), Marked: u.form == byMarker}, true
}

// loose returns the first lettered or bracketed run that states episodes with
// no season before it. One number after a " - " or between spaces is none:
// that is Absolute's.
func (r *reading) loose() (Span, bool) {
	if len(r.shapes) > 0 {
		return Span{}, false
	}
	for i := range r.runs {
		u := &r.runs[i]
		if u.form == byDash && len(u.nums) == 1 || u.form == bySpace && len(u.nums) == 1 || !u.states() {
			continue
		}
		if _, seasoned := r.seasonOf(u); seasoned {
			continue
		}
		if first, last, ok := u.episodes(); ok {
			return Span{First: first, Last: last, From: u.from, To: u.to()}, true
		}
	}
	return Span{}, false
}

// season decides by the first form PRESENT, whether or not its digits are
// readable: a token too wide for an int is unreadable rather than absent, so
// falling through would answer with a different notation's season.
func (r *reading) season() Stated {
	if st, found := r.seasonStatement(); found {
		n, err := strconv.Atoi(st.digits)
		if err != nil {
			return Stated{} // Atoi clamps an overflowing number and returns it beside the error
		}
		return Stated{N: n, From: st.at, To: st.end, Has: true}
	}
	for _, s := range r.shapes {
		if s.cross {
			n, _ := strconv.Atoi(s.season) // at most two digits
			return Stated{N: n, From: s.at, To: s.at + len(s.season), Has: true}
		}
	}
	return Stated{}
}

// statesEpisode reports whether the name states an episode, as one number or a
// range: a marker, an E##, EP## or Episode N, or bare digits after a season
// statement, as " - 05" or as a range right after it or opening a bracket
// ("S2 01-12", "S2 [01 ~ 12]"). Other bare digits may be a title's, a volume's
// ("Vol.1-6"), a bit depth's ("10 bit"), a CRC's or a date's.
func (r *reading) statesEpisode() bool {
	if len(r.shapes) > 0 || r.half != nil {
		return true
	}
	return slices.ContainsFunc(r.runs, func(u run) bool {
		return u.states() && (u.form.lettered() || r.afterSeason(&u))
	})
}

// absolute returns the episode a name with no marker states by one number: the
// last " - NN", since a title's number comes first, else the first E##, EP## or
// Episode N, else the last spaced NN that is no bit depth and that a space, the
// name's end or a file suffix follows ("Mob Psycho 100 05.mkv" states 5, "Show
// 02 10 bits" 2). A range's number or a bracketed bare one is none.
func (r *reading) absolute() (Span, bool) {
	if len(r.shapes) > 0 {
		return Span{}, false
	}
	var dash, word, spaced *run
	for i := range r.runs {
		u := &r.runs[i]
		if len(u.nums) != 1 || !u.readsAlone() || u.half {
			continue
		}
		switch u.form {
		case byDash:
			// A number a word follows opens the episode's title ("11 - 511 Kinderheim").
			if dash == nil || u.closed || !dash.closed {
				dash = u
			}
		case byE, byWord:
			word = cmp.Or(word, u)
		case bySpace:
			spaced = u
		case byMarker, byRange:
			// a marker's episode is no absolute number, and a range states no one episode
		}
	}
	u := cmp.Or(dash, word, spaced)
	if u == nil {
		return Span{}, false
	}
	n, err := strconv.Atoi(u.nums[0])
	if err != nil {
		return Span{}, false
	}
	return Span{First: n, Last: n, From: u.from, To: u.end}, true
}

// leading returns the number the name begins with: its first token, one to
// three digits, followed by one of " ._-", so a resolution ("1080p") or a year
// ("2011 - ") is none.
func leading(name string) (int, bool) {
	end := digitEnd(name, 0)
	if end == 0 || end > 3 || end == len(name) || !strings.ContainsRune(" ._-", rune(name[end])) {
		return 0, false
	}
	n, _ := strconv.Atoi(name[:end]) // at most three digits
	return n, true
}

// seasonStatement returns the first S## token, else the first "Season N".
func (r *reading) seasonStatement() (statement, bool) {
	for _, word := range []bool{false, true} {
		for _, st := range r.stated {
			if st.word == word {
				return st, true
			}
		}
	}
	return statement{}, false
}

// afterSeason reports whether u stands after a season statement.
func (r *reading) afterSeason(u *run) bool {
	return len(r.stated) > 0 && r.stated[0].end <= u.at
}

// seasonOf returns the season u claims under: its marker's, else the latest
// season statement ending before it.
func (r *reading) seasonOf(u *run) (int, bool) {
	digits := u.season
	if digits == "" {
		for _, st := range r.stated {
			if st.end > u.at {
				break
			}
			digits = st.digits
		}
	}
	if digits == "" {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	return n, err == nil
}

// statement is a season statement's digits and the offset just past them;
// word marks a "Season N".
type statement struct {
	digits  string
	at, end int
	word    bool
}

// form is how a run's first number states an episode.
type form uint8

const (
	byMarker form = iota + 1 // an S##E## or ##x## marker's episode
	byE                      // E05
	byWord                   // EP05, Ep 05, Episode 5
	byDash                   // " - 05"
	bySpace                  // " 05 "
	byRange                  // "S2 01-12", "[01 ~ 12]": bare digits opening a range
)

// lettered reports whether f writes a letter before its number, which then
// states an episode whatever follows it.
func (f form) lettered() bool { return f == byMarker || f == byE || f == byWord }

// run is one episode number, or several joined by a range joiner ("E01-E12",
// "01 ~ 12", "S01E01E02"). season holds a marker's season digits; any other
// run takes the latest season statement before it. A range states an episode
// set in every notation, so a name stating one is no season pack.
type run struct {
	season string
	text   string
	nums   []string
	at     int
	from   int
	end    int
	form   form
	closed bool
	half   bool
	listed bool
}

// readsAlone reports whether u's first number is an episode number by its own
// digits: a bare-digit form or an E## needs two or more, as zero-padded
// notation writes them, so a group's "E1" or a "1-2" is none; a marker, EP##
// or Episode N reads any.
func (u *run) readsAlone() bool {
	return u.form == byMarker || u.form == byWord || u.form == byDash && u.closed || len(u.nums[0]) >= 2
}

// states reports whether u states episodes: one number it reads alone but a
// spaced one ("10 bit"), a range whose first number it reads alone, or a
// lettered run's first number whatever follows it. Bare digits that are no
// range state none ("2014-06-02").
func (u *run) states() bool {
	switch {
	case u.half:
		return false
	case len(u.nums) == 1:
		return u.readsAlone()
	case u.form.lettered():
		return true
	}
	_, _, isRange := u.span()
	return isRange && u.readsAlone()
}

// span returns a range's first and last episode. Its numbers must not
// decrease and the last must not pass maxRangeEpisode, so a date
// ("2014-06-02") or a year is no range.
func (u *run) span() (first, last int, ok bool) {
	if len(u.nums) < 2 {
		return 0, 0, false
	}
	prev := -1
	for _, d := range u.nums {
		n, err := strconv.Atoi(d)
		if err != nil || n < prev {
			return 0, 0, false
		}
		prev = n
	}
	first, _ = strconv.Atoi(u.nums[0])
	return first, prev, prev <= maxRangeEpisode
}

// episodes returns the episodes a stating run states: its range, else its first
// number.
func (u *run) episodes() (first, last int, ok bool) {
	if first, last, ok := u.span(); ok {
		return first, last, true
	}
	n, err := strconv.Atoi(u.nums[0])
	return n, n, err == nil
}

// to returns where the run's episodes end in the name: numbers that go down
// are no range, so then the first one alone counts ("E05-E02").
func (u *run) to() int {
	if _, _, ok := u.span(); ok || len(u.nums) == 1 {
		return u.end
	}
	return u.at + strings.Index(u.text, u.nums[0]) + len(u.nums[0])
}

// token is one run of ASCII letters and digits. Every other byte, a non-ASCII
// one included, separates tokens; before and after are the separator runs
// around it. inside reports a token within [] or (), where CRCs, resolutions
// and bit depths stand: there eight hex digits are a CRC, bare digits read
// only as a range, and a spaced hyphen joins one ("[01 - 12]"). leads reports
// the first token after an opening bracket.
type token struct {
	text, before, after string
	at                  int
	inside, leads       bool
	group               bool // in the bracket the name begins with, which names who made it
}

func tokenize(name string) []token {
	var toks []token
	depth, sep := 0, 0
	opened := false
	group := strings.HasPrefix(name, "[")
	for i := 0; i < len(name); {
		if !isAlnum(name[i]) {
			switch name[i] {
			case '[', '(':
				depth++
				opened = true
			case ']', ')':
				depth = max(depth-1, 0)
				opened = false
				group = false
			}
			i++
			continue
		}
		end := i + 1
		for end < len(name) && isAlnum(name[end]) {
			end++
		}
		if n := len(toks); n > 0 {
			toks[n-1].after = name[sep:i]
		}
		toks = append(toks, token{text: name[i:end], before: name[sep:i], at: i, inside: depth > 0, leads: opened && depth > 0, group: group})
		sep, i, opened = end, end, false
	}
	if n := len(toks); n > 0 {
		toks[n-1].after = name[sep:]
	}
	return toks
}

// read classifies name's tokens in order. The token after one that added a
// run extends that run when a range joiner separates them and it is a number
// in the run's notation. Only a run is extended, so a codec's or an audio
// tag's digits ("x264-E02", "H.264-E05", "5.1-E02") start no range and the E##
// after them is a number of its own.
func read(name string) reading {
	var r reading
	toks := tokenize(name)
	r.extra = extraOf(toks)
	open := false // the previous token added or extended a run
	rangeAt := -1 // the token right after a season statement of its own
	for k := 0; k < len(toks); k++ {
		t := toks[k]
		if t.group {
			continue
		}
		if open && r.extend(toks, k) {
			r.readTail(toks, k)
			continue
		}
		runs := len(r.runs)
		lower := strings.ToLower(t.text)
		switch {
		case markerRe.MatchString(t.text):
			r.readMarkers(toks, k)
		case cross(t.text) != "":
			r.readCross(&t)
		case lower[0] == 's' && len(lower) > 1 && digitEnd(lower, 1) == len(lower):
			k, rangeAt = r.readSeason(toks, k)
		case strings.HasPrefix(lower, "season"):
			k, rangeAt = r.readSeasonWord(toks, k)
		case t.inside && crc(t.text):
		default:
			k = r.readNumber(toks, k, lower, k == rangeAt || t.leads)
		}
		open = len(r.runs) > runs
		if open {
			r.readTail(toks, k)
		}
	}
	r.keepText(name)
	return r
}

// keepText gives every run the name from its first number on, for run.to.
func (r *reading) keepText(name string) {
	for i := range r.runs {
		r.runs[i].text = name[r.runs[i].at:]
	}
}

// readCross records a season and episode an x parts ("1x05").
func (r *reading) readCross(t *token) {
	x := cross(t.text)
	season := t.text[:digitEnd(t.text, 0)]
	end := t.at + bare(t.text)
	r.shapes = append(r.shapes, shape{season: season, episode: x, at: t.at, end: end, cross: true})
	r.runs = append(r.runs, run{nums: []string{x}, season: season, at: t.at + len(season) + 1, from: t.at, end: end, form: byMarker})
}

// readSeason records an S## token, with the E## token after it as a marker
// ("S01 E01"). It returns the last token it read and, for a lone S##, the
// token after it, where bare digits may open a range (-1 otherwise).
func (r *reading) readSeason(toks []token, k int) (last, anchor int) {
	t := toks[k]
	r.stated = append(r.stated, statement{digits: t.text[1:], at: t.at, end: t.at + len(t.text)})
	if k+1 == len(toks) || !joinsMarker(toks[k+1].before) {
		return k, k + 1
	}
	nums := eNumbers(toks[k+1].text)
	if nums == nil && len(toks[k+1].text) > 2 && strings.EqualFold(toks[k+1].text[:2], "ep") {
		if digits, ok := number(toks[k+1].text[2:]); ok {
			nums = []string{digits}
		}
	}
	if nums == nil {
		return k, k + 1
	}
	e := toks[k+1]
	r.shapes = append(r.shapes, shape{season: t.text[1:], episode: nums[0], at: t.at, end: e.at + strings.Index(e.text, nums[0]) + len(nums[0])})
	r.addGlued(&run{nums: nums, season: t.text[1:], at: e.at, from: t.at, end: e.at + bare(e.text), form: byMarker})
	return k + 1, -1
}

// readSeasonWord records a "Season N" as readSeason does an S##.
func (r *reading) readSeasonWord(toks []token, k int) (last, anchor int) {
	digits, at, used := wordNumber(toks, k, len("season"))
	if digits == "" {
		return k, -1
	}
	r.stated = append(r.stated, statement{digits: digits, at: toks[k].at, end: at + len(digits), word: true})
	return k + used, k + used + 1
}

// readMarkers records every S##E## marker in t and adds a run at the last
// one's episode, with the E## runs glued after it ("S01E01E02").
func (r *reading) readMarkers(toks []token, k int) {
	t := toks[k]
	ms := markerRe.FindAllStringSubmatchIndex(t.text, -1)
	for _, m := range ms {
		r.shapes = append(r.shapes, shape{season: t.text[m[2]:m[3]], episode: t.text[m[4]:m[5]], at: t.at + m[0], end: t.at + m[1]})
		r.stated = append(r.stated, statement{digits: t.text[m[2]:m[3]], at: t.at + m[0], end: t.at + m[3]})
	}
	last := ms[len(ms)-1]
	nums := append([]string{t.text[last[4]:last[5]]}, eNumbers(t.text[last[1]:])...)
	r.addGlued(&run{
		nums: nums, season: t.text[last[2]:last[3]], at: t.at + last[4], from: t.at + last[0], end: t.at + bare(t.text), form: byMarker,
	})
}

// addGlued adds the run of numbers one token holds. "E01E02" is a range, but
// "E01E03" names two episodes and not the one between, so each is a run.
func (r *reading) addGlued(u *run) {
	first, last, ok := u.span()
	if !ok || last-first == len(u.nums)-1 {
		r.runs = append(r.runs, *u)
		return
	}
	for _, d := range u.nums {
		one := *u
		one.nums, one.listed = []string{d}, true
		r.runs = append(r.runs, one)
	}
}

// readNumber reads an episode number, an E## token, an EP## or Episode N, or
// bare digits as readDigits does, and returns the last token it read.
func (r *reading) readNumber(toks []token, k int, lower string, anchored bool) int {
	t := toks[k]
	if nums := eNumbers(t.text); nums != nil {
		r.addGlued(&run{nums: nums, at: t.at, from: t.at, end: t.at + bare(t.text), form: byE})
		return k
	}
	for _, word := range []string{"episode", "ep"} {
		if strings.HasPrefix(lower, word) {
			if digits, at, used := wordNumber(toks, k, len(word)); digits != "" {
				r.runs = append(r.runs, run{nums: []string{digits}, at: at, from: t.at, end: at + len(digits), form: byWord})
				return k + used
			}
			return k
		}
	}
	return r.readDigits(toks, k, anchored)
}

// readDigits reads bare digits: outside brackets a number after " - " or
// spaced as spacedEnd says, and, where anchored (right after a season statement or
// opening a bracket), digits a range joiner parts from the next number.
// Unanchored, such digits are a volume's, a part's or a title's ("Vol.1-6")
// and it skips them whole. It returns the last token it read.
func (r *reading) readDigits(toks []token, k int, anchored bool) int {
	t := toks[k]
	digits, ok := number(t.text)
	u := run{nums: []string{digits}, at: t.at, from: t.at, end: t.at + len(digits)}
	e := numberEnd(toks, k)
	switch {
	case !ok || !numberEnds(toks, k) || year(digits):
	case !t.inside && strings.HasSuffix(t.before, " - "):
		u.form, u.closed = byDash, closes(toks, e)
		r.runs = append(r.runs, u)
	case k+1 < len(toks) && joinsNumber(toks[k+1]):
		if anchored {
			u.form = byRange
			r.runs = append(r.runs, u)
			return k
		}
		for k+1 < len(toks) && joinsNumber(toks[k+1]) {
			k++
		}
	case !t.inside && (spacedNumber(toks, k, e, digits) || dottedNumber(toks, k, digits)) && !countsOther(toks, k):
		u.form = bySpace
		r.runs = append(r.runs, u)
	}
	return k
}

// numberEnd returns the token the number at token k ends with: the one after
// it when a point parts them ("07.5", "14v2.1").
func numberEnd(toks []token, k int) int {
	if pointed(toks, k) {
		return k + 1
	}
	return k
}

// pointed reports whether one or two digits follow token k's number after a
// point and end there, unlike the "5.1" of a sound, a date and a title that
// begins with a number ("S02E13.5.Minutes.Earlier").
func pointed(toks []token, k int) bool {
	if k+1 == len(toks) || toks[k].after != "." || bitDepth(toks, k+1) {
		return false
	}
	digits, ok := number(toks[k+1].text)
	if !ok || len(digits) > 2 {
		return false
	}
	a := toks[k+1].after
	return a == "" || a[0] == ' ' || a[0] == ']' || a[0] == ')' || spacedEnd(toks, k+1)
}

// numberEnds reports whether nothing glued to the number at token k makes it
// part of something else, as in "100%" and "00's".
func numberEnds(toks []token, k int) bool {
	a := toks[k].after
	return a == "" || strings.IndexByte(" .-~[]()+,&", a[0]) >= 0
}

// closes reports whether a bracket, a " - ", the name's end or a file suffix
// follows token k, so nothing goes on after its number.
func closes(toks []token, k int) bool {
	a := toks[k].after
	return a == "" || strings.HasPrefix(a, " - ") || strings.HasPrefix(strings.TrimLeft(a, " "), "[") ||
		strings.HasPrefix(strings.TrimLeft(a, " "), "(") || a[0] != ' ' && spacedEnd(toks, k)
}

// spacedNumber reports whether the number at token k stands between spaces as an
// episode's: at the end of the title ("Claymore 01 (BD"), or padded with a zero
// where words go on ("DB 067 Short"), since "Gundam 0083 Afterglow" and "Gundam
// 00 A Wakening" are titles.
// It ends at token e.
func spacedNumber(toks []token, k, e int, digits string) bool {
	next := k+1 < len(toks) && joinsNext(toks[k+1].before, digits, toks[k+1].text)
	if !strings.HasSuffix(toks[k].before, " ") || !spacedEnd(toks, e) && !next || bitDepth(toks, k) || titled(toks, k) {
		return false
	}
	return (closes(toks, e) || padded(digits) || next) && (len(digits) <= 3 || digits[0] != '0') // "Gundam 0079"
}

// dottedNumber reports whether the number at token k stands between dots as an
// episode's ("Dragon.Ball.Z.001.480p"). A number of a title does the same
// ("Oceans.11.2001"), so it is padded with a zero or the name begins with who
// made it, as fan releases do ("[B2E].One_Outs.11.x264"); beside another number
// it is a part of a date or a sound.
func dottedNumber(toks []token, k int, digits string) bool {
	t := toks[k]
	if t.before != "." || t.after != "." || k == 0 || k+1 == len(toks) || len(digits) < 2 || len(digits) > 3 {
		return false
	}
	_, prev := number(toks[k-1].text)
	_, next := number(toks[k+1].text)
	return !prev && !next && (padded(digits) || toks[0].group)
}

// padded reports whether digits are two or three with a zero before them.
func padded(digits string) bool {
	return len(digits) >= 2 && len(digits) <= 3 && digits[0] == '0' && strings.Trim(digits, "0") != ""
}

// countsOther reports whether the word before the number at token k counts
// something else than episodes: "Vol. 1", "Movie 13".
func countsOther(toks []token, k int) bool {
	if k == 0 {
		return false
	}
	switch strings.ToLower(toks[k-1].text) {
	case "vol", "volume", "disc", "disk", "cd", "part", "movie", "film":
		return true
	}
	return false
}

// titled reports whether the spaced number at token k opens the title
// ("[Grp] 11 Eyes"): only a " - " after it makes it an episode there.
func titled(toks []token, k int) bool {
	return (k == 0 || toks[k-1].group && !toks[k].group) && !strings.HasPrefix(toks[k].after, " - ")
}

// year reports whether digits spell a year a film or show can have.
func year(digits string) bool {
	return len(digits) == 4 && (digits[:2] == "19" || digits[:2] == "20")
}

// readTail reads what follows the number of the run token k added or extended:
// a point and more digits, which take the run back unless they are a version's
// ("14v2.1"), and a version.
func (r *reading) readTail(toks []token, k int) {
	u := &r.runs[len(r.runs)-1]
	t := toks[k]
	glued := bare(t.text)
	if glued == len(t.text) && pointed(toks, k) {
		r.between(u, toks[k+1])
		k++
		t = toks[k]
		glued = bare(t.text)
	}
	switch {
	case r.version.Has:
	case glued < len(t.text):
		r.version = versionAt(t.text[glued:], t.at+glued)
	case k+1 < len(toks) && version(toks[k+1].text):
		r.version = versionAt(toks[k+1].text, toks[k+1].at)
	}
}

// between moves u's episode, whose number goes on in token point, to Between.
func (r *reading) between(u *run, point token) {
	alone := u.readsAlone() // "Evangelion 2.0" states no episode
	u.half = true
	if u.form == byMarker {
		r.shapes[len(r.shapes)-1].half = true
	}
	n, err := strconv.Atoi(u.nums[len(u.nums)-1])
	if err != nil || !alone || len(u.nums) > 1 || r.half != nil {
		return
	}
	digits, _ := number(point.text)
	h := Span{First: n, Last: n, From: u.from, To: point.at + len(digits), Marked: u.form == byMarker}
	if season, ok := r.seasonOf(u); ok {
		h.Season = season
	}
	r.half = &h
}

func versionAt(s string, at int) Stated {
	n, err := strconv.Atoi(s[1:])
	return Stated{N: n, From: at, To: at + len(s), Has: err == nil}
}

// bare returns the length of an episode token without its version suffix.
func bare(s string) int {
	if i := strings.LastIndexAny(s, "vV"); i > 0 && version(s[i:]) {
		return i
	}
	return len(s)
}

// spacedEnd reports whether a spaced number ends at token k: a space follows
// it, the name ends there, or only a dotted file suffix does (".mkv",
// ".en.srt"). A suffix token starts with a letter, so a dotted year or
// resolution (".2010", ".1080p") is none.
func spacedEnd(toks []token, k int) bool {
	t := toks[k]
	if strings.HasPrefix(t.after, " ") || k+1 == len(toks) && t.after == "" {
		return true
	}
	tail := toks[k+1:]
	if t.after != "." || len(tail) == 0 || len(tail) > maxSuffixes || tail[len(tail)-1].after != "" {
		return false
	}
	for i, s := range tail {
		if i > 0 && s.before != "." || len(s.text) > maxSuffixLen || !isLetter(s.text[0]) {
			return false
		}
	}
	return true
}

// bitDepth reports whether the token after k is "bit" or "bits", as in
// "10 bits".
func bitDepth(toks []token, k int) bool {
	return k+1 < len(toks) && (strings.EqualFold(toks[k+1].text, "bit") || strings.EqualFold(toks[k+1].text, "bits"))
}

// extend joins t to the last run when a range joiner precedes it and t is a
// number in the run's notation: digits, an E## after an E## or a marker, an
// EP## after an EP##.
func (r *reading) extend(toks []token, k int) bool {
	t := toks[k]
	u := &r.runs[len(r.runs)-1]
	if u.half || bitDepth(toks, k) {
		return false
	}
	nums, lettered := u.further(t.text)
	if len(nums) == 0 || !joinsRange(t.before, lettered, t.inside) && !joinsNext(t.before, u.nums[len(u.nums)-1], nums[0]) {
		return false
	}
	u.nums = append(u.nums, nums...)
	u.end = t.at + bare(t.text)
	return true
}

// further reads text as a further number of u in its notation; lettered is
// whether an E stands before it.
func (u *run) further(text string) (nums []string, lettered bool) {
	if digits, ok := number(text); ok {
		return []string{digits}, false
	}
	if u.form == byMarker || u.form == byE {
		if glued := eNumbers(text); glued != nil {
			return glued, true
		}
	}
	if (u.form == byMarker || u.form == byWord) && len(text) > 2 && strings.EqualFold(text[:2], "ep") {
		if digits, ok := number(text[2:]); ok {
			return []string{digits}, false
		}
	}
	return nil, false
}

// wordNumber reads the number a spelled-out word ending at prefix states,
// glued to it ("EP05") or after one or two of " ._" or a "-" ("Ep. 05",
// "Season 2"), and how many tokens past k it read. A " - " joins none, since
// it opens the dash form ("2nd Season - 05").
func wordNumber(toks []token, k, prefix int) (digits string, at, used int) {
	t := toks[k]
	if rest := t.text[prefix:]; rest != "" {
		if digits, ok := number(rest); ok {
			return digits, t.at + prefix, 0
		}
		return "", 0, 0
	}
	if k+1 < len(toks) {
		sep := toks[k+1].before
		if sep == "-" || len(sep) <= 2 && strings.Trim(sep, " ._") == "" {
			if digits, ok := number(toks[k+1].text); ok {
				return digits, toks[k+1].at, 1
			}
		}
	}
	return "", 0, 0
}

// joinsMarker reports whether sep may part an S## from its E## ("S01 E01",
// "S01.E05"); a wider gap ("S01 - - - E05") reaches across unrelated text.
func joinsMarker(sep string) bool {
	return len(sep) <= 3 && strings.Trim(sep, " ._-") == ""
}

// joinsRange reports whether sep joins two numbers into a range: a hyphen, a
// tilde with optional spaces, a dot before an E## ("E01.E02") or, inside
// brackets, a spaced hyphen. Outside them a " - " parts a title's number from
// an episode's ("Show 100 - 05").
func joinsRange(sep string, beforeE, inside bool) bool {
	j := strings.Trim(sep, " ")
	return sep == "-" || j == "~" || inside && j == "-" || beforeE && sep == "."
}

// joinsNext reports whether sep joins a number to the one right after it, as in
// "031&032", two episodes in one file.
func joinsNext(sep, a, b string) bool {
	first, aErr := strconv.Atoi(a)
	second, bErr := strconv.Atoi(b)
	return (sep == "&" || sep == "+") && aErr == nil && bErr == nil && second == first+1
}

// joinsNumber reports whether t is a number a range joiner parts from the
// token before it.
func joinsNumber(t token) bool {
	_, ok := number(t.text)
	return ok && joinsRange(t.before, false, t.inside)
}

// crc reports whether s is eight hex digits, a CRC-32 as release names write
// one in brackets ("E5A2C3D1", "E0123456").
func crc(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i := range len(s) {
		if !isDigit(s[i]) && (s[i]|0x20 < 'a' || s[i]|0x20 > 'f') {
			return false
		}
	}
	return true
}

// cross returns the episode digits of a whole ##x## token, or "". The episode
// half needs two or three digits, as real notation pads ("01x08") while an
// aspect ratio does not ("4x3", "16x9"); a resolution ("1920x1080") is too wide
// for either half.
func cross(s string) string {
	x := digitEnd(s, 0)
	if x == 0 || x > 2 || x == len(s) || s[x]|0x20 != 'x' {
		return ""
	}
	end := digitEnd(s, x+1)
	if end < len(s) && !version(s[end:]) || end-x < 3 || end-x > 4 {
		return ""
	}
	return s[x+1 : end]
}

// eNumbers reads a token of E## runs ("E05", "E01E02") with an optional
// version suffix ("E05v2"), or returns nil.
func eNumbers(s string) []string {
	var nums []string
	i := 0
	for i < len(s) && s[i]|0x20 == 'e' {
		end := digitEnd(s, i+1)
		if end == i+1 {
			return nil
		}
		nums = append(nums, s[i+1:end])
		i = end
	}
	if i < len(s) && !version(s[i:]) {
		return nil
	}
	return nums
}

// number reads a token of digits with an optional version suffix ("05v2").
func number(s string) (digits string, ok bool) {
	end := digitEnd(s, 0)
	if end == 0 || end < len(s) && !version(s[end:]) {
		return "", false
	}
	return s[:end], true
}

func version(s string) bool {
	return len(s) > 1 && s[0]|0x20 == 'v' && digitEnd(s, 1) == len(s)
}

func digitEnd(s string, i int) int {
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

func isAlnum(b byte) bool {
	return isDigit(b) || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isLetter(b byte) bool { return isAlnum(b) && !isDigit(b) }
