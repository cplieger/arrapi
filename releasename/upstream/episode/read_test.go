// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors

package episode

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func mustChoose(t *testing.T, name string) (SetReading, Reading) {
	t.Helper()
	got := Read(t.Context(), SetSonarrV4, name)
	rd, ok := chosen(got)
	if !ok {
		t.Fatalf("%q: outcome %v %v, no chosen reading", name, got.Outcome, got.Refusal)
	}
	if got.Outcome != OutcomeRead {
		t.Fatalf("%q: outcome %v with a chosen reading", name, got.Outcome)
	}
	return got, rd
}

func token(rd Reading, c Capture) (Token, bool) {
	for _, tok := range rd.Captures {
		if tok.Capture == c {
			return tok, true
		}
	}
	return Token{}, false
}

// Sonarr's SingleEpisodeParserFixture.should_parse_split_episode at the pin.
func TestReadSplitEpisode(t *testing.T) {
	_, rd := mustChoose(t, "Series.Title.S06E01b.Fade.Out.Fade.in.Part.2.1080p.DSNP.WEB-DL.AAC2.0.H.264-FLUX")
	in := rd.Info
	if rd.Title.Value != "Series Title" || in.Season != 6 || in.Episodes != (Range{First: 1, Last: 1, OK: true}) {
		t.Errorf("title %q season %d episodes %+v, want Series Title 6 1..1", rd.Title.Value, in.Season, in.Episodes)
	}
	if !in.SplitEpisode || in.FullSeason || in.Absolute.OK {
		t.Errorf("split %v full season %v absolute %+v, want split only", in.SplitEpisode, in.FullSeason, in.Absolute)
	}
}

// Sonarr's DailyEpisodeParserFixture.should_parse_daily_episode_with_multiple_parts.
func TestReadDailyPart(t *testing.T) {
	for name, part := range map[string]int{
		"Series.Title.2015.09.07.Part1.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr":  1,
		"Series.Title.2015.09.07.Part2.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr":  2,
		"Series.Title.2015.09.07.Part.1.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr": 1,
		"Series.Title.2015.09.07.Part.2.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr": 2,
	} {
		t.Run(name, func(t *testing.T) {
			_, rd := mustChoose(t, name)
			if rd.Title.Value != "Series Title" || rd.Info.AirDate != "2015-09-07" || rd.Info.DailyPart != part || !rd.Info.Daily {
				t.Errorf("title %q air date %q part %d daily %v, want Series Title 2015-09-07 %d", rd.Title.Value, rd.Info.AirDate, rd.Info.DailyPart, rd.Info.Daily, part)
			}
		})
	}
}

// TestReadDailyDST: a host in a zone whose clocks jumped at midnight on the
// air date still reads it (America/Sao_Paulo, 4 Nov 2018).
func TestReadDailyDST(t *testing.T) {
	zone, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	local := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = local })
	_, rd := mustChoose(t, "Series.Title.2018.11.04.720p.HDTV.x264-Grp")
	if rd.Info.AirDate != "2018-11-04" {
		t.Errorf("air date %q, want 2018-11-04", rd.Info.AirDate)
	}
}

// TestReadDailyCutoff pins Sonarr v4's cutoff: an air date up to local
// tomorrow reads, the day after it does not (Parser.cs:1216).
func TestReadDailyCutoff(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 12, 17, 23, 30, 0, 0, time.Local) }
	t.Cleanup(func() { now = time.Now })
	for date, want := range map[string]bool{"2026.12.17": true, "2026.12.18": true, "2026.12.19": false} {
		t.Run(date, func(t *testing.T) {
			got := Read(t.Context(), SetSonarrV4, "Series.Title."+date+".720p.HDTV.x264-Grp")
			if _, ok := chosen(got); ok != want {
				t.Errorf("chosen %v, want %v (outcome %v)", ok, want, got.Outcome)
			}
		})
	}
}

// TestReadTitleKey pins CleanSeriesTitle: articles and punctuation dropped,
// lower case, accents removed (Sonarr's NormalizeSeriesTitleFixture shape).
func TestReadTitleKey(t *testing.T) {
	_, rd := mustChoose(t, "The.Séries.and.Title.S01E01.720p.HDTV.x264-Grp")
	if rd.Title.Value != "The Séries and Title" || rd.TitleKey != "theseriestitle" {
		t.Errorf("title %q key %q, want The Séries and Title, theseriestitle", rd.Title.Value, rd.TitleKey)
	}
}

func TestReadSpansGiven(t *testing.T) {
	name := "Series.Title.S06E01b.Fade.Out.Fade.in.Part.2.1080p.DSNP.WEB-DL.AAC2.0.H.264-FLUX"
	_, rd := mustChoose(t, name)
	if rd.Title.Span != (Span{Origin: OriginGiven, Start: 0, End: 12}) {
		t.Errorf("title span %+v, want given [0,12)", rd.Title.Span)
	}
	season, ok := token(rd, CaptureSeason)
	if !ok || season.Raw != "06" || season.Span != (Span{Origin: OriginGiven, Start: 14, End: 16}) ||
		season.Marker != (Span{Origin: OriginGiven, Start: 13, End: 16}) || season.Form != FormSPrefix {
		t.Errorf("season token %+v, want 06 at [14,16), marker S06 [13,16), S prefix", season)
	}
	ep, ok := token(rd, CaptureEpisode)
	if !ok || ep.Raw != "01" || ep.Number != (Number{Int: 1, OK: true}) || ep.Span != (Span{Origin: OriginGiven, Start: 17, End: 19}) ||
		ep.Marker != (Span{Origin: OriginGiven, Start: 16, End: 19}) || ep.Form != FormEPrefix {
		t.Errorf("episode token %+v, want 01 at [17,19), marker E01 [16,19), E prefix", ep)
	}
	if got := name[ep.Span.Start:ep.Span.End]; got != ep.Raw {
		t.Errorf("name[%d:%d] = %q, want %q", ep.Span.Start, ep.Span.End, got, ep.Raw)
	}
}

// TestReadSpansRewritten pins the splice contract on a PreSubstitution
// rebuild: copied runes keep their spans, a capture holding an inserted rune
// has none.
func TestReadSpansRewritten(t *testing.T) {
	name := "[Grp][中文][Show Name S02][05][1080p]"
	got := Read(t.Context(), SetSonarrV4, name)
	if len(got.Readings) == 0 {
		t.Fatalf("no reading: outcome %v", got.Outcome)
	}
	if got.Subgroup.Value != "Grp" || got.Subgroup.Span != (Span{Origin: OriginGiven, Start: 1, End: 4}) {
		t.Errorf("subgroup %+v, want Grp at [1,4)", got.Subgroup)
	}
	found, inserted := false, false
	for _, rd := range got.Readings {
		for _, tok := range rd.Captures {
			if tok.Raw == "05" {
				found = true
				if tok.Span != (Span{Origin: OriginGiven, Start: 29, End: 31}) {
					t.Errorf("rule %d: %v 05 span %+v, want given [29,31)", rd.Line, tok.Capture, tok.Span)
				}
			}
			if strings.Contains(tok.Raw, "S2") {
				inserted = true
				if tok.Span.Origin != OriginRewritten {
					t.Errorf("rule %d: %v %q holds the inserted S, span %+v", rd.Line, tok.Capture, tok.Raw, tok.Span)
				}
			}
		}
	}
	if !found || !inserted {
		t.Errorf("capture of 05 %v, capture holding the inserted S %v; want both", found, inserted)
	}
}

// TestReadReversed: a reversed name reads as Sonarr reads it forward, and
// its multi-rune captures, whose origins run backwards, have no span.
func TestReadReversed(t *testing.T) {
	_, rd := mustChoose(t, "puorG-462x.VTDH.p027.20E10S.wohS")
	if rd.Title.Value != "Show" || rd.Info.Season != 1 || rd.Info.Episodes != (Range{First: 2, Last: 2, OK: true}) {
		t.Errorf("title %q season %d episodes %+v, want Show S1E2", rd.Title.Value, rd.Info.Season, rd.Info.Episodes)
	}
	if rd.Title.Span.Origin != OriginRewritten {
		t.Errorf("title span %+v, want rewritten", rd.Title.Span)
	}
}

// TestReadCompetingRules: rules after the chosen one keep their own decode
// and never change the choice (oracle row "One Piece - 1234": S12E34).
func TestReadCompetingRules(t *testing.T) {
	got, rd := mustChoose(t, "One Piece - 1234 [1080p]")
	if rd.Info.Season != 12 || rd.Info.Episodes != (Range{First: 34, Last: 34, OK: true}) {
		t.Fatalf("chose season %d episodes %+v, want S12E34", rd.Info.Season, rd.Info.Episodes)
	}
	later := false
	for _, r := range got.Readings {
		if r.Rule > rd.Rule && r.Accepted && r.Info.Absolute == (Range{First: 1234, Last: 1234, OK: true}) {
			later = true
		}
		if r.Chosen && r.Rule != rd.Rule {
			t.Errorf("rule %d also chosen", r.Rule)
		}
	}
	if !later {
		t.Error("no later accepted reading of absolute 1234")
	}
}

// TestReadExceptionEndsTheChoice: a conversion Sonarr's catch turns into
// "unable to parse" ends the choice (oracle rows "Show ２０２４ S01E01").
func TestReadExceptionEndsTheChoice(t *testing.T) {
	for _, name := range []string{"Show ２０２４ S01E01 1080p", "Show.S01.Part.０２.720p.HDTV-Grp"} {
		t.Run(name, func(t *testing.T) {
			got := Read(t.Context(), SetSonarrV4, name)
			if got.Outcome != OutcomeNoReading {
				t.Fatalf("outcome %v %v, want no reading", got.Outcome, got.Refusal)
			}
			if _, ok := chosen(got); ok {
				t.Error("a reading is chosen")
			}
		})
	}
}

// TestReadInvalidDateEndsTheChoice: an ambiguous date throws
// InvalidDateException, which ends the choice (Parser.cs:1184).
func TestReadInvalidDateEndsTheChoice(t *testing.T) {
	got := Read(t.Context(), SetSonarrV4, "Series Title 04-05-2017 720p HDTV-Grp")
	if _, ok := chosen(got); ok || got.Outcome != OutcomeNoReading {
		t.Errorf("outcome %v, want no reading", got.Outcome)
	}
}

// TestReadQualityPostStep: ParseQuality throws on a version digit .NET
// cannot convert, so an accepted reading is not chosen.
func TestReadQualityPostStep(t *testing.T) {
	got := Read(t.Context(), SetSonarrV4, "Series.Title.S01E01.v٢.720p.HDTV-Grp")
	if len(got.Readings) == 0 || !got.Readings[0].Accepted {
		t.Fatalf("readings %+v, want the first accepted", got.Readings)
	}
	if _, ok := chosen(got); ok || got.Outcome != OutcomeNoReading {
		t.Errorf("outcome %v, want no reading", got.Outcome)
	}
}

func TestReadRefusals(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		in   string
		want ReadReason
	}{
		{"length", t.Context(), strings.Repeat("a", MaxNameLen+1), ReasonLength},
		{"utf8", t.Context(), "Show.S01E01\xff", ReasonUTF8},
		{"rune", t.Context(), "Show K S01E02 720p", ReasonRune},
		{"rune after .NET 6", t.Context(), "Show\u1C89S01E05-06 1080p", ReasonRune},
		{"canceled", canceled, "Show.S01E01.720p", ReasonCanceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Read(tc.ctx, SetSonarrV4, tc.in)
			if got.Outcome != OutcomeRefused || got.Refusal != tc.want || got.Readings != nil {
				t.Errorf("outcome %v %v readings %d, want refused %v with none", got.Outcome, got.Refusal, len(got.Readings), tc.want)
			}
		})
	}
	if got := Read(t.Context(), SetSonarrV4, strings.Repeat("a", MaxNameLen)); got.Outcome == OutcomeRefused {
		t.Errorf("a name of MaxNameLen bytes is refused: %v", got.Refusal)
	}
}

// TestReadSetBudget gives the set a budget that runs out at once and no match
// timeout, so only the set deadline can refuse.
func TestReadSetBudget(t *testing.T) {
	got := readSet(t.Context(), SetSonarrV4, unboundedV4, "Show.S01E01.720p", time.Nanosecond)
	if got.Outcome != OutcomeRefused || got.Refusal != ReasonBudget {
		t.Errorf("outcome %v %v, want refused budget", got.Outcome, got.Refusal)
	}
}

// TestReadLongNames reads long names near MaxNameLen, read and near misses,
// with the production match timeout and set budget: none may run out of
// time. The budgets are for the production build, so a race build skips it.
func TestReadLongNames(t *testing.T) {
	if raceDetector {
		t.Skip("the race detector slows the engine past the production budgets")
	}
	for _, tc := range []struct {
		name string
		want Outcome
	}{
		{strings.Repeat("Show.Name.", 48) + "S01E05.720p", OutcomeRead},
		{strings.Repeat("Show.Name.", 49) + "S01E", OutcomeNoReading},
		{"[Grp] " + strings.Repeat("Show Name ", 48) + "- 05 [1080p]", OutcomeRead},
		{"[Grp] " + strings.Repeat("Show Name ", 49) + "- 0", OutcomeNoReading},
	} {
		got := Read(t.Context(), SetSonarrV4, tc.name)
		if got.Outcome != tc.want {
			t.Errorf("%d bytes: outcome %v %v, want %v", len(tc.name), got.Outcome, got.Refusal, tc.want)
		}
	}
}

// TestMatchTimeout runs one engine call past its match timeout with no set
// budget: the clock reports it as the budget.
func TestMatchTimeout(t *testing.T) {
	re, err := compile(&pattern{expr: `^(a+)+$`}, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newClock(t.Context(), 0).matches(re, newText(strings.Repeat("a", 40)+"!")); !errors.Is(err, errBudget) {
		t.Errorf("err %v, want errBudget", err)
	}
}

// TestReadAbsentSpans: a name with no subgroup or hash has none, apart from
// an empty capture.
func TestReadAbsentSpans(t *testing.T) {
	got, rd := mustChoose(t, "Show.Name.S01E01.720p.HDTV.x264-Grp")
	none := Span{Origin: OriginNone}
	for what, sp := range map[string]Span{
		"set subgroup": got.Subgroup.Span, "crc": got.CRC.Span,
		"subgroup": rd.Info.Subgroup.Span, "hash": rd.Info.ReleaseHash.Span,
	} {
		if sp != none {
			t.Errorf("%s span %+v, want none", what, sp)
		}
	}
}

// TestReadEmptyTitle: a title group that did not match has no span; one that
// matched nothing, or that the decode trims to nothing, has an empty span at
// its place in the name.
func TestReadEmptyTitle(t *testing.T) {
	for _, tc := range []struct {
		name string
		line int
		want Span
	}{
		{"S03E01.S03E02.720p.HDTV.X264-DIMENSION", 75, Span{Origin: OriginNone}},
		{"S01E05", 291, Span{Origin: OriginGiven}},
		{" - S01E05 - 720p", 223, Span{Origin: OriginGiven, Start: 1, End: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, rd := range Read(t.Context(), SetSonarrV4, tc.name).Readings {
				if rd.Line == tc.line {
					if rd.Title.Value != "" || rd.Title.Span != tc.want {
						t.Errorf("title %+v, want empty with span %+v", rd.Title, tc.want)
					}
					return
				}
			}
			t.Errorf("no reading from rule line %d", tc.line)
		})
	}
}

// TestReadWordMarkers pins the marker of a number the rules read after a
// word, from Sonarr's MiniSeriesEpisodeParserFixture and oracle rows.
func TestReadWordMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, marker string
		capture      Capture
	}{
		{"The.Big.Series.Leader.Part.2.DSR.XviD-SYS", "Part.2", CaptureEpisode},
		{"Series and Show 2012 Part 1 REPACK 720p HDTV x264 2HD", "Part 1", CaptureEpisode},
		{"Series.Name.Part.One.720p.HDTV.x264-Grp", "Part.One", CaptureEpisode},
		{"The.Series.S07.Vol.1.1080p.NF.WEBRip.DD5.1.x264-NTb", "Vol.1", CaptureSeasonPart},
		{"13 Series Se.1 afl.2-3-4 [VTM]", "Se.1", CaptureSeason},
		{"13 Series Se.1 afl.2-3-4 [VTM]", "afl.2", CaptureEpisode},
		{"Series Title - Temporada 1 [HDTV 720p][Cap.101][AC3 5.1 Castellano][www.pctnew.ORG]", "Cap.1", CaptureSeason},
		{"Series / S1E1-10 of 10 [2023, HEVC, HDR10, Dolby Vision, WEB-DL 2160p] [Hybrid] 3 XX + Original", "of 10", CaptureEpisodeCount},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			at := strings.Index(tc.name, tc.marker)
			want := Span{Origin: OriginGiven, Start: at, End: at + len(tc.marker)}
			for _, rd := range Read(t.Context(), SetSonarrV4, tc.name).Readings {
				for _, tok := range rd.Captures {
					if tok.Capture == tc.capture && tok.Marker == want {
						if tok.Form != FormWord {
							t.Errorf("form %v, want word", tok.Form)
						}
						return
					}
				}
			}
			t.Errorf("no capture with marker %q at %+v", tc.marker, want)
		})
	}
}

func TestReadUnknownSet(t *testing.T) {
	if got := Read(t.Context(), Set(0), "Show.S01E01"); got.Outcome != 0 || got.Readings != nil {
		t.Errorf("got %+v, want the zero SetReading", got)
	}
}

// TestReadMarkers pins each number's marker and form on the chosen reading,
// as the rule's slots in testdata/markers.txt read them. Names are oracle
// rows (S01.E.01, 01 ~ 12, afl.3 en 4) or follow the report rule line that
// chooses them.
func TestReadMarkers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		marker  string
		capture Capture
		nth     int // the capture's occurrence among the reading's captures of its kind
		at      int // the marker's byte offset in name
		form    Form
	}{
		{"2x04x05.720p.BluRay-FUTV", "2x04", CaptureEpisode, 0, 0, FormX},
		{"2x04x05.720p.BluRay-FUTV", "x05", CaptureEpisode, 1, 4, FormX},
		{"Show.1x05x06.720p.HDTV-Grp", "1x05", CaptureEpisode, 0, 5, FormX},
		{"Show.1x05x06.720p.HDTV-Grp", "x06", CaptureEpisode, 1, 9, FormX},
		{"Show.1xx05.720p.HDTV-Grp", "1xx05", CaptureEpisode, 0, 5, FormX},
		{"Show.S01xE05.720p.HDTV-Grp", "xE05", CaptureEpisode, 0, 8, FormEPrefix},
		{"Show.S02EE05.720p.HDTV-Grp", "EE05", CaptureEpisode, 0, 8, FormEPrefix},
		{"Series.Title.S01.E.01.English.AC3.DL.1080p.BluRay-Sonarr", "S01", CaptureSeason, 0, 13, FormSPrefix},
		{"Series.Title.S01.E.01.English.AC3.DL.1080p.BluRay-Sonarr", "E.01", CaptureEpisode, 0, 17, FormEPrefix},
		{"Show.S01E05-E06.720p.HDTV-Grp", "E06", CaptureEpisode, 1, 12, FormEPrefix},
		{"Show.S01E05-06.720p.HDTV-Grp", "06", CaptureEpisode, 1, 12, FormDash},
		{"Show (S01E05) 720p", "S01", CaptureSeason, 0, 6, FormSPrefix},
		{"[REQ] S01E05 720p HDTV x264-Grp", "S01", CaptureSeason, 0, 6, FormSPrefix},
		{"[Grp] Show - 01 ~ 12 [1080p]", "01", CaptureAbsolute, 0, 13, FormDash},
		{"[Grp] Show - 01 ~ 12 [1080p]", "~ 12", CaptureAbsolute, 1, 16, FormTilde},
		{"[Grp] The Part - 05 [1080p]", "05", CaptureAbsolute, 0, 17, FormDash},
		{"[Grp] Show #05 [1080p]", "#05", CaptureAbsolute, 0, 11, FormHash},
		{"Show [01-02] [1080p] [ABCDEF12]", "[01", CaptureAbsolute, 0, 5, FormBracket},
		{"Show [01-02] [1080p] [ABCDEF12]", "02", CaptureAbsolute, 1, 9, FormDash},
		{"Show.Name.Part:2.720p.HDTV.x264-Grp", "Part:2", CaptureEpisode, 0, 10, FormWord},
		{"Show Name Episode . 12 720p", "Episode . 12", CaptureAbsolute, 0, 10, FormWord},
		{"The Series (2020).2024-04-05.12.34.56", "2020", CaptureTitleYear, 0, 12, FormBare}, // line 67
		{"The Series (2020).2024-04-05.12.34.56", "2024", CaptureAirYear, 0, 18, FormBare},
		{"Show.2024.04.05.BonusS02E03", "S02", CaptureSeason, 0, 21, FormSPrefix}, // line 203
		{"Show.2024.04.05.BonusS02E03", "E03", CaptureEpisode, 0, 24, FormEPrefix},
		{"Show.Name.Part#2.720p.HDTV.x264-Grp", "Part#2", CaptureEpisode, 0, 10, FormWord}, // line 267: \W takes the #
		{"Show / S1#05 [Group]", "05", CaptureEpisode, 0, 10, FormBare},                    // line 211: \W takes the #
		{"Show / (S1[ 05) [Group]", "05", CaptureEpisode, 0, 12, FormBare},
		{"Show / S1-05 [Group]", "05", CaptureEpisode, 0, 10, FormBare}, // \W takes the -, which no slot writes
		{"Show / S1#05-06 of 10 [Group]", "06", CaptureEpisode, 1, 13, FormDash},
		{"Show / S1#05-06 of 10 [Group]", "of 10", CaptureEpisodeCount, 0, 16, FormWord},
		{"Show (S1#05) / Other (S2E01)", "05", CaptureEpisode, 0, 9, FormBare}, // line 299
		{"Series T Se.3 afl.3 en 4", "Se.3", CaptureSeason, 0, 9, FormWord},    // line 402
		{"Series T Se.3 afl.3 en 4", "afl.3", CaptureEpisode, 0, 14, FormWord},
		{"Series T Se.3 afl.3 en 4", "4", CaptureEpisode, 1, 23, FormDash},
		{"Show.S01ex05", "ex05", CaptureEpisode, 0, 8, FormX}, // line 223
		{"Show.S01EE05.720p", "EE05", CaptureEpisode, 0, 8, FormEPrefix},
		{"Show.S01xE05.720p", "xE05", CaptureEpisode, 0, 8, FormEPrefix},
		{"Show.S01x05.720p.HDTV-Grp", "x05", CaptureEpisode, 0, 8, FormX},
		{"Show.Name.S01e01-e02.720p", "e02", CaptureEpisode, 1, 17, FormEPrefix},
		{"Show [HDTV][Cap.101-102]", "Cap.1", CaptureSeason, 0, 12, FormWord}, // line 357
		{"Show [HDTV][Cap.101-102]", "1", CaptureSeason, 1, 20, FormDash},
		{"Show.1x12345", "1", CaptureSeason, 0, 5, FormBare}, // line 311
		{"Show.1x12345", "1x12345", CaptureEpisode, 0, 5, FormX},
		{"Show.S01.P02.720p", "P02", CaptureSeasonPart, 0, 9, FormOther},           // line 243
		{"Show Complete Series S01-03 720p", "03", CaptureSeason, 1, 25, FormDash}, // line 239
		{"Show Complete Series S01-S03", "S03", CaptureSeason, 1, 25, FormSPrefix},
		{"[Grp] Show - 01-02 [ABCDEF12]", "02", CaptureAbsolute, 1, 16, FormDash}, // line 131
		{"Show.Part.One.HDTV", "Part.One", CaptureEpisode, 0, 5, FormWord},        // line 271
		{"Show [Season 2]", "Season 2", CaptureSeason, 0, 6, FormWord},            // line 454
		{"Show #123 720p", "123", CaptureAbsolute, 0, 6, FormBare},                // line 446: \W takes the #, which no slot writes
		{"Show [01x05] [Group]", "01", CaptureSeason, 0, 6, FormBare},             // line 325: the [ encloses the pair
		{"Show [01x05] [Group]", "01x05", CaptureEpisode, 0, 6, FormX},
		{"Show [S01x05] [Group]", "S01", CaptureSeason, 0, 6, FormSPrefix},
		{"Show [S01x05] [Group]", "x05", CaptureEpisode, 0, 9, FormX},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			_, rd := mustChoose(t, tc.name)
			tok, ok := nthToken(rd, tc.capture, tc.nth)
			if !ok {
				t.Fatalf("%q: no capture %d of kind %d", tc.name, tc.nth, tc.capture)
			}
			want := Span{Origin: OriginGiven, Start: tc.at, End: tc.at + len(tc.marker)}
			if tok.Marker != want || tok.Form != tc.form {
				t.Errorf("%q: marker %+v form %v, want %+v %v", tc.name, tok.Marker, tok.Form, want, tc.form)
			}
		})
	}
}

func nthToken(rd Reading, c Capture, n int) (Token, bool) {
	for _, tok := range rd.Captures {
		if tok.Capture != c {
			continue
		}
		if n == 0 {
			return tok, true
		}
		n--
	}
	return Token{}, false
}

// TestReadSubgroupTrailing: the first rule's subgroup is reported where it
// is, here after the episode (rule line 179).
func TestReadSubgroupTrailing(t *testing.T) {
	got, rd := mustChoose(t, "Show.Episode.12.[Group]")
	want := Text{Value: "Group", Span: Span{Origin: OriginGiven, Start: 17, End: 22}}
	if rd.Line != 179 || got.Subgroup != want || rd.Info.Subgroup != want {
		t.Errorf("line %d subgroup %+v, info %+v; want line 179 and %+v", rd.Line, got.Subgroup, rd.Info.Subgroup, want)
	}
}

// TestReadTitleRewrittenEmpty: a title RequestInfoRegex deletes whole is
// empty with no offsets (rule line 295 captures [REQ] as the title).
func TestReadTitleRewrittenEmpty(t *testing.T) {
	for _, rd := range Read(t.Context(), SetSonarrV4, "[REQ] S01E05 720p HDTV x264-Grp").Readings {
		if rd.Line == 295 {
			if rd.Title != (Text{Span: Span{Origin: OriginRewritten}}) {
				t.Errorf("title %+v, want empty and rewritten", rd.Title)
			}
			return
		}
	}
	t.Error("no reading from rule line 295")
}

// TestReadCultureRunes: a season pack whose release tokens hold a rune
// Sonarr's culture compare ignores, or reads as a letter of "special", is
// refused; one with certified runes reads.
func TestReadCultureRunes(t *testing.T) {
	for _, r := range []string{"\u061c", "\u0640", "\u180e", "\u200b"} {
		got := Read(t.Context(), SetSonarrV4, "Show.S01.Spe"+r+"cial.720p.HDTV.x264-Grp")
		if got.Outcome != OutcomeRefused || got.Refusal != ReasonRune {
			t.Errorf("U+%04X: outcome %v %v, want refused rune", []rune(r)[0], got.Outcome, got.Refusal)
		}
	}
	for _, name := range []string{"Show.S01.Specia\u1ddd.720p.HDTV.x264-Grp", "Show.S01.Special\ufe0f.720p.HDTV.x264-Grp"} {
		if got := Read(t.Context(), SetSonarrV4, name); got.Outcome != OutcomeRefused || got.Refusal != ReasonRune {
			t.Errorf("%q: outcome %v %v, want refused rune", name, got.Outcome, got.Refusal)
		}
	}
	if got := Read(t.Context(), SetSonarrV4, "Show.S01.720p.HDTV.x264-Grp\t\u1de4pecial"); got.Outcome != OutcomeRefused || got.Refusal != ReasonRune {
		t.Errorf("a combining s after a tab: outcome %v %v, want refused rune", got.Outcome, got.Refusal)
	}
	_, rd := mustChoose(t, "Show.S01.Special.720p.HDTV.x264-Grp")
	if !rd.Info.Special || rd.Info.FullSeason {
		t.Errorf("special %v full season %v, want a special", rd.Info.Special, rd.Info.FullSeason)
	}
	_, rd = mustChoose(t, "[Grp] \u9032\u6483\u306e\u5de8\u4eba S01 [1080p]")
	if !rd.Info.FullSeason {
		t.Errorf("full season %v, want a season pack", rd.Info.FullSeason)
	}
}

// TestReplaceAllCap: the six-digit date rewrite refuses a text it grows past
// maxWorkingRunes, as every other rewrite does.
func TestReplaceAllCap(t *testing.T) {
	grow := func(b *builder, occ text) {
		b.insert([]rune("20"))
		b.copy(occ, 0, occ.len())
	}
	in := newText(strings.Repeat("123456 ", maxWorkingRunes/7))
	if _, err := replaceAll(in, []rune("123456"), grow); !errors.Is(err, errLength) {
		t.Errorf("err %v, want errLength", err)
	}
	if out, err := replaceAll(newText("a 123456"), []rune("123456"), grow); err != nil || out.String() != "a 20123456" {
		t.Errorf("got %q, %v; want a 20123456", out.String(), err)
	}
}

// cancelAt is a context that reads as canceled from a given time on. The
// engine calls below run past their match timeout, which is longer, so the
// check before a call sees a live context and the check after it a canceled
// one, however often either check reads Err.
type cancelAt struct {
	context.Context
	at      time.Time
	sawLive bool
}

func (c *cancelAt) Err() error {
	if time.Now().Before(c.at) {
		c.sawLive = true
		return nil
	}
	return context.Canceled
}

// TestMatchTimeoutCanceled: a caller cancel seen after an engine call that
// timed out reads as canceled, not as the budget: in first, in the first
// call of matches, and in its call for the next match.
func TestMatchTimeoutCanceled(t *testing.T) {
	const timeout = 100 * time.Millisecond
	re, err := compile(&pattern{expr: `b|(a+)+$`}, timeout)
	if err != nil {
		t.Fatal(err)
	}
	stuck := newText(strings.Repeat("a", 40) + "!")
	next := newText("b" + strings.Repeat("a", 40) + "!")
	for name, call := range map[string]func(*clock) error{
		"first":         func(c *clock) error { _, _, err := c.first(re, stuck); return err },
		"matches first": func(c *clock) error { _, err := c.matches(re, stuck); return err },
		"matches next":  func(c *clock) error { _, err := c.matches(re, next); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(newClock(t.Context(), 0)); !errors.Is(err, errBudget) {
				t.Fatalf("no cancel: err %v, want the engine's timeout as errBudget", err)
			}
			ctx := &cancelAt{Context: t.Context(), at: time.Now().Add(timeout / 2)}
			err := call(newClock(ctx, 0))
			if !ctx.sawLive {
				t.Fatal("the context was canceled before the engine call")
			}
			if !errors.Is(err, errCanceled) {
				t.Errorf("late cancel: err %v, want errCanceled", err)
			}
		})
	}
}
