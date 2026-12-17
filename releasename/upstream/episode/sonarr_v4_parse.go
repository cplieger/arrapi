// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
//
// Ported to Go and modified by cplieger on 17 Dec 2026 from Sonarr's
// src/NzbDrone.Core/Parser/Parser.cs (ParseTitle, ValidateBeforeParsing,
// RemoveFileExtension, ParseMatchCollection, GetSeriesTitleInfo,
// CleanSeriesTitle, GetSubGroup, GetReleaseHash, ParseNumber, ParseDecimal),
// QualityParser.cs (ParseQualityName, as far as its Unknown decision, and
// ParseQualityModifiers' conversions), StringExtensions.cs (RemoveAccent) and
// Model/ParsedEpisodeInfo.cs (IsPossibleSpecialEpisode), at commit
// cab419ade8ac7fcab5bf80394ee492abd35d5f5a (v4.0.20.3014). The port keeps
// every byte offset's origin, decodes every rule that matches, and leaves out
// the language, release group and quality results.

package episode

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type sonarrV4 struct{}

func (sonarrV4) commit() string { return sonarrV4Table.commit }

// now is DateTime.Now, Sonarr's clock for the daily cutoff.
var now = time.Now

type v4Rules struct {
	extensions map[string]bool

	preSubstitution, reportTitle, rejectHashed, seasonFolder []*regex

	reversedTitle, normalize, percent, fileExtension, simpleTitle      *regex
	websitePrefix, websitePostfix, sixDigitAirDate, cleanTorrentSuffix *regex
	cleanQualityBrackets, yearInTitle, requestInfo                     *regex

	quality qualityRules
	numbers []string
}

var v4 = sync.OnceValue(func() *v4Rules {
	t := &sonarrV4Table
	r := &v4Rules{
		preSubstitution:      mustCompileAll(t.preSubstitution),
		reportTitle:          mustCompileAll(t.reportTitle),
		rejectHashed:         mustCompileAll(t.rejectHashed),
		seasonFolder:         mustCompileAll(t.seasonFolder),
		reversedTitle:        mustCompile(t.reversedTitle),
		normalize:            mustCompile(t.normalize),
		percent:              mustCompile(t.percent),
		fileExtension:        mustCompile(t.fileExtension),
		simpleTitle:          mustCompile(t.simpleTitle),
		websitePrefix:        mustCompile(t.websitePrefix),
		websitePostfix:       mustCompile(t.websitePostfix),
		sixDigitAirDate:      mustCompile(t.sixDigitAirDate),
		cleanTorrentSuffix:   mustCompile(t.cleanTorrentSuffix),
		cleanQualityBrackets: mustCompile(t.cleanQualityBrackets),
		yearInTitle:          mustCompile(t.yearInTitle),
		requestInfo:          mustCompile(t.requestInfo),
		quality:              compileQuality(t),
		numbers:              t.numbers,
		extensions:           map[string]bool{".par2": true, ".nzb": true},
	}
	for _, e := range t.mediaExtensions {
		r.extensions[strings.ToLower(e)] = true
	}
	return r
})

// read is ParseTitle: the rewrite steps, then every rule's decode.
func (sonarrV4) read(c *clock, name string) (SetReading, error) {
	v := v4()
	title := newText(name)
	if ok, err := v.validateBeforeParsing(c, title); err != nil || !ok {
		return SetReading{Outcome: OutcomeNoReading}, err
	}
	rev, err := c.isMatch(v.reversedTitle, title)
	if err != nil {
		return SetReading{}, err
	}
	if rev {
		if title, err = v.reverseTitle(c, title); err != nil {
			return SetReading{}, err
		}
	}
	releaseTitle, err := v.removeFileExtension(c, title)
	if err != nil {
		return SetReading{}, err
	}
	releaseTitle = replaceRunes(replaceRunes(releaseTitle, '【', '['), '】', ']')
	for _, re := range v.preSubstitution {
		if releaseTitle, _, err = c.replace(re, releaseTitle); err != nil {
			return SetReading{}, err
		}
	}
	simple, err := v.simplify(c, releaseTitle)
	if errors.Is(err, errThrow) {
		return SetReading{Outcome: OutcomeNoReading}, nil
	}
	if err != nil {
		return SetReading{}, err
	}
	return v.readRules(c, simple, releaseTitle, title)
}

// reverseTitle is ParseTitle's reversed-name step: the name without its
// extension reversed, then the original text from that length on.
func (v *v4Rules) reverseTitle(c *clock, title text) (text, error) {
	wo, err := v.removeFileExtension(c, title)
	if err != nil {
		return text{}, err
	}
	var b builder
	b.copy(reverse(wo, wo.len()), 0, wo.len())
	b.copy(title, min(wo.len(), title.len()), title.len())
	return b.t, nil
}

func (v *v4Rules) simplify(c *clock, releaseTitle text) (text, error) {
	simple, _, err := c.replace(v.simpleTitle, releaseTitle)
	for _, re := range []*regex{v.websitePrefix, v.websitePostfix, v.cleanTorrentSuffix} {
		if err != nil {
			return text{}, err
		}
		simple, _, err = c.replace(re, simple)
	}
	if err != nil {
		return text{}, err
	}
	var qerr error
	simple, _, err = c.replaceFunc(v.cleanQualityBrackets, simple, func(b *builder, m match) {
		known, err := v.quality.known(c, m.m.String())
		if err != nil {
			qerr = err
			return
		}
		if !known {
			keep(simple)(b, m)
		}
	})
	if qerr != nil {
		return text{}, qerr
	}
	if err != nil {
		return text{}, err
	}
	m, ok, err := c.first(v.sixDigitAirDate, simple)
	if err != nil || !ok {
		return simple, err
	}
	year, month := groupText(simple, m, "airyear").len(), groupText(simple, m, "airmonth").len()
	if groupString(m, "airmonth") == "00" && groupString(m, "airday") == "00" {
		return simple, nil
	}
	airdate := groupText(simple, m, "airdate")
	return replaceAll(simple, airdate.runes, func(b *builder, occ text) {
		// Every occurrence equals the matched airdate, so fixedDate
		// "20{year}.{month}.{day}" copies this occurrence's own digits.
		b.insert([]rune("20"))
		b.copy(occ, 0, year)
		b.insert([]rune("."))
		b.copy(occ, year, year+month)
		b.insert([]rune("."))
		b.copy(occ, year+month, occ.len())
	}), nil
}

func (v *v4Rules) validateBeforeParsing(c *clock, title text) (bool, error) {
	lower := strings.ToLower(title.String())
	if strings.Contains(lower, "password") && strings.Contains(lower, "yenc") {
		return false, nil
	}
	if !slices.ContainsFunc(title.runes, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return false, nil
	}
	wo, err := v.removeFileExtension(c, title)
	if err != nil {
		return false, err
	}
	for _, set := range [][]*regex{v.rejectHashed, v.seasonFolder} {
		for _, re := range set {
			if ok, err := c.isMatch(re, wo); err != nil || ok {
				return false, err
			}
		}
	}
	return true, nil
}

func (v *v4Rules) removeFileExtension(c *clock, t text) (text, error) {
	out, _, err := c.replaceFunc(v.fileExtension, t, func(b *builder, m match) {
		if !v.extensions[strings.ToLower(m.m.String())] {
			keep(t)(b, m)
		}
	})
	return out, err
}

// decoded is one rule's decode: ParseMatchCollection's result, or why none.
type decoded struct {
	info          Info
	releaseTokens text
	err           error // errThrow or errInvalidDate: the decode threw
	accepted      bool
}

func (v *v4Rules) readRules(c *clock, simple, releaseTitle, title text) (SetReading, error) {
	out := SetReading{Outcome: OutcomeNoReading}
	choosing := true
	for i, re := range v.reportTitle {
		ms, err := c.matches(re, simple)
		if err != nil {
			return SetReading{}, err
		}
		if len(ms) == 0 {
			continue
		}
		seriesName, err := v.seriesName(c, simple, ms[0])
		if err != nil {
			return SetReading{}, err
		}
		d, err := v.parseMatchCollection(c, simple, ms, releaseTitle, seriesName)
		if err != nil {
			return SetReading{}, err
		}
		key, err := v.cleanSeriesTitle(c, seriesName.String())
		if err != nil {
			return SetReading{}, err
		}
		r := Reading{
			Rule: i, Line: re.line, Accepted: d.accepted, Captures: v.tokens(simple, ms),
			Title: textOf(seriesName), TitleKey: key,
		}
		if d.accepted {
			r.Info = d.info
		}
		if len(out.Readings) == 0 {
			out.Prefix = textOf(groupText(simple, ms[0], "subgroup"))
			out.CRC = releaseHash(simple, ms[0])
		}
		if choosing {
			switch {
			case d.err != nil:
				choosing = false
			case d.accepted:
				choosing = false
				ok, err := v.postSteps(c, &r.Info, d.releaseTokens, title, simple, ms[0], seriesName.String())
				if err != nil {
					return SetReading{}, err
				}
				if ok {
					r.Chosen = true
					out.Outcome = OutcomeRead
				}
			}
		}
		out.Readings = append(out.Readings, r)
	}
	return out, nil
}

// postSteps runs what ParseTitle does after an accepted decode: the Special
// override, ParseQuality's conversions, the subgroup and the hash. It reports
// false when a step throws, which ends Sonarr's parse with no result.
func (v *v4Rules) postSteps(c *clock, info *Info, releaseTokens, title, simple text, m0 match, seriesTitle string) (bool, error) {
	if info.FullSeason {
		special, err := containsIgnoreCase(releaseTokens, "special")
		if err != nil {
			return false, err
		}
		if special {
			info.FullSeason, info.Special = false, true
			info.PossibleSpecial = possibleSpecialFor(*info, seriesTitle)
		}
	}
	if err := v.quality.parseQuality(c, title.String()); err != nil {
		if errors.Is(err, errThrow) {
			return false, nil
		}
		return false, err
	}
	info.Subgroup = textOf(groupText(simple, m0, "subgroup"))
	info.ReleaseHash = releaseHash(simple, m0)
	return true, nil
}

// seriesName is ParseMatchCollection's first two lines.
func (v *v4Rules) seriesName(c *clock, simple text, m0 match) (text, error) {
	name := replaceRunes(replaceRunes(groupText(simple, m0, "title"), '.', ' '), '_', ' ')
	name, _, err := c.replaceFunc(v.requestInfo, name, func(*builder, match) {})
	if err != nil {
		return text{}, err
	}
	return trimRune(name, ' '), nil
}

func (v *v4Rules) parseMatchCollection(c *clock, simple text, ms []match, releaseTitle, seriesName text) (decoded, error) {
	m0 := ms[0]
	airYear, _ := tryParseInt32(groupString(m0, "airyear"))
	last := endIndex(m0, "title")
	var info Info
	if airYear < 1900 {
		episodes, absolute := 0, 0
		for _, m := range ms {
			ep, abs := captures(m, "episode"), captures(m, "absoluteepisode")
			if len(ep) > 0 {
				first, err := v.parseNumber(ep[0].String())
				if err != nil {
					return throwOrRefuse(err)
				}
				lastEp, err := v.parseNumber(ep[len(ep)-1].String())
				if err != nil {
					return throwOrRefuse(err)
				}
				if first > lastEp {
					return decoded{}, nil
				}
				info.Episodes = Range{First: first, Last: lastEp, OK: true}
				episodes = lastEp - first + 1
				last = max(last, ep[len(ep)-1].RuneIndex+ep[len(ep)-1].RuneLength)
				if success(m, "special") {
					info.Special = true
				}
				if success(m, "splitepisode") {
					info.SplitEpisode = true
				}
			}
			if len(abs) > 0 {
				first, err := parseDecimal(abs[0].String())
				if err != nil {
					return throwOrRefuse(err)
				}
				lastAbs, err := parseDecimal(abs[len(abs)-1].String())
				if err != nil {
					return throwOrRefuse(err)
				}
				if first.cmp(lastAbs) > 0 {
					return decoded{}, nil
				}
				if !first.integral() || !lastAbs.integral() {
					if len(abs) != 1 {
						return decoded{}, nil
					}
					info.SpecialAbsolute = []string{abs[0].String()}
					info.Special = true
					last = max(last, abs[0].RuneIndex+abs[0].RuneLength)
				} else {
					info.Absolute = Range{First: first.int(), Last: lastAbs.int(), OK: true}
					absolute = lastAbs.int() - first.int() + 1
					if success(m, "special") {
						info.Special = true
					}
					last = max(last, abs[len(abs)-1].RuneIndex+abs[len(abs)-1].RuneLength)
				}
			}
			if len(ep) == 0 && len(abs) == 0 {
				if !isNullOrWhiteSpace(groupString(m0, "extras")) {
					info.SeasonExtra = true
				}
				if part := groupString(m0, "seasonpart"); !isNullOrWhiteSpace(part) {
					n, err := convertToInt32(part)
					if err != nil {
						return decoded{err: err}, nil
					}
					info.SeasonPart, info.PartialSeason = n, true
				} else {
					info.FullSeason = true
				}
			}
			if len(ep) == 2 && success(m0, "episodecount") && ep[1].String() == groupString(m0, "episodecount") {
				info.Episodes, episodes = Range{}, 0
				info.FullSeason = true
			}
		}
		var seasons []int
		for _, s := range captures(m0, "season") {
			if n, ok := tryParseInt32(s.String()); ok {
				seasons = append(seasons, n)
				last = max(last, s.RuneIndex+s.RuneLength)
			}
		}
		if distinct(seasons) > 1 {
			info.MultiSeason = true
		}
		switch {
		case len(seasons) > 0:
			info.Season = seasons[0]
		case absolute == 0 && episodes > 0:
			info.Season, info.MiniSeries = 1, true
		}
	} else {
		date, err := v.airDate(m0, airYear)
		if err != nil {
			return decoded{err: err}, nil
		}
		for _, g := range []string{"airyear", "airmonth", "airday"} {
			last = max(last, endIndex(m0, g))
		}
		info.AirDate, info.Daily = date, true
		if success(m0, "part") {
			n, err := convertToInt32(groupString(m0, "part"))
			if err != nil {
				return decoded{err: err}, nil
			}
			info.DailyPart = n
		}
	}
	tokens := releaseTitle
	if last < releaseTitle.len() {
		tokens = releaseTitle.slice(last, releaseTitle.len())
	}
	if err := v.seriesTitleInfo(c, seriesName); err != nil {
		if errors.Is(err, errThrow) {
			return decoded{err: err}, nil
		}
		return decoded{}, err
	}
	info.AbsoluteNumbers = info.Absolute.OK
	info.PossibleSpecial = possibleSpecialFor(info, seriesName.String())
	return decoded{info: info, releaseTokens: tokens, accepted: true}, nil
}

// throwOrRefuse turns a ParseNumber failure into the decode's throw, or keeps
// a refusal.
func throwOrRefuse(err error) (decoded, error) {
	if errors.Is(err, errThrow) {
		return decoded{err: err}, nil
	}
	return decoded{}, err
}

// airDate is the daily branch of ParseMatchCollection up to the result.
func (v *v4Rules) airDate(m0 match, year int) (string, error) {
	var month, day int
	if success(m0, "ambiguousairmonth") && success(m0, "ambiguousairday") {
		am, err := convertToInt32(groupString(m0, "ambiguousairmonth"))
		if err != nil {
			return "", err
		}
		ad, err := convertToInt32(groupString(m0, "ambiguousairday"))
		if err != nil {
			return "", err
		}
		if ad <= 12 && am <= 12 {
			return "", errInvalidDate
		}
		month, day = am, ad
	} else {
		var err error
		if month, err = convertToInt32(groupString(m0, "airmonth")); err != nil {
			return "", err
		}
		if day, err = convertToInt32(groupString(m0, "airday")); err != nil {
			return "", err
		}
		if month > 12 {
			month, day = day, month
		}
	}
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.Local)
	if year > 9999 || month < 1 || month > 12 || day < 1 || date.Day() != day || int(date.Month()) != month {
		return "", errInvalidDate
	}
	t := now()
	tomorrow := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.Local)
	if date.After(tomorrow) {
		return "", errInvalidDate
	}
	if date.Before(time.Date(1970, 1, 1, 0, 0, 0, 0, time.Local)) && isNullOrWhiteSpace(groupString(m0, "titleyear")) {
		return "", errInvalidDate
	}
	return date.Format(time.DateOnly), nil
}

// seriesTitleInfo is GetSeriesTitleInfo as far as it can throw: the year
// conversion. Its title fields reach no reading.
func (v *v4Rules) seriesTitleInfo(c *clock, title text) error {
	m, ok, err := c.first(v.yearInTitle, title)
	if err != nil || !ok {
		return err
	}
	_, err = convertToInt32(groupString(m, "year"))
	return err
}

// parseNumber is ParseNumber.
func (v *v4Rules) parseNumber(value string) (int, error) {
	normalized, err := convertToNumerals(normalizeKC(value))
	if err != nil {
		return 0, err
	}
	if n, ok := tryParseInt32(normalized); ok {
		return n, nil
	}
	if i := slices.Index(v.numbers, strings.ToLower(value)); i >= 0 {
		return i, nil
	}
	return 0, errThrow
}

// parseDecimal is ParseDecimal.
func parseDecimal(value string) (decimalValue, error) {
	normalized, err := convertToNumerals(normalizeKC(value))
	if err != nil {
		return decimalValue{}, err
	}
	d, ok := parseDecimalValue(normalized)
	if !ok {
		return decimalValue{}, errThrow
	}
	return d, nil
}

// cleanSeriesTitle is CleanSeriesTitle with v4's RemoveAccent.
func (v *v4Rules) cleanSeriesTitle(c *clock, title string) (string, error) {
	if isNullOrWhiteSpace(title) || tryParseInt64(title) {
		return title, nil
	}
	t, _, err := c.replace(v.percent, newText(title))
	if err != nil {
		return "", err
	}
	t, _, err = c.replace(v.normalize, t)
	if err != nil {
		return "", err
	}
	return removeAccent(strings.ToLower(t.String())), nil
}

// removeAccent is StringExtensions.RemoveAccent: FormD, drop the
// non-spacing marks, then FormC.
func removeAccent(s string) string {
	d := norm.NFD.String(s)
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, d))
}

// possibleSpecialFor is ParsedEpisodeInfo.IsPossibleSpecialEpisode.
func possibleSpecialFor(info Info, seriesTitle string) bool {
	episodes := 0
	if info.Episodes.OK {
		episodes = info.Episodes.Last - info.Episodes.First + 1
	}
	noTitle := isNullOrWhiteSpace(seriesTitle)
	return (info.AirDate == "" && noTitle && (episodes == 0 || info.Season == 0)) ||
		(!noTitle && info.Special) ||
		(episodes == 1 && info.Episodes.First == 0)
}

// releaseHash is GetReleaseHash, with the span of what it keeps.
func releaseHash(simple text, m0 match) Text {
	h := groupText(simple, m0, "hash")
	if h.len() == 0 && !success(m0, "hash") {
		return Text{Span: Span{Origin: OriginNone}}
	}
	i, j := 0, h.len()
	isBracket := func(r rune) bool { return r == '[' || r == ']' || r == '(' || r == ')' }
	for i < j && isBracket(h.runes[i]) {
		i++
	}
	for j > i && isBracket(h.runes[j-1]) {
		j--
	}
	kept := h.slice(i, j)
	if kept.String() == "1280x720" {
		return Text{Span: Span{Origin: OriginNone}}
	}
	return textOf(kept)
}
