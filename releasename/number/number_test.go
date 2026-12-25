package number_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4/releasename/number"
)

func one(season, episode int) []number.Span {
	return []number.Span{{Season: season, First: episode, Last: episode}}
}

// plain is spans without their places, which TestPlaces checks.
func plain(spans []number.Span) []number.Span {
	var out []number.Span
	for _, s := range spans {
		out = append(out, number.Span{Season: s.Season, First: s.First, Last: s.Last})
	}
	return out
}

func span(season, first, last int) []number.Span {
	return []number.Span{{Season: season, First: first, Last: last}}
}

// Names whose neighbours of a number once changed what it said.
func TestNeighbours(t *testing.T) {
	list := []number.Span{{Season: 1, First: 1, Last: 1}, {Season: 1, First: 3, Last: 3}}
	for name, want := range map[string][]number.Span{
		"Show.S01E05-10-bit.mkv":          one(1, 5),
		"Show.S01E01E03.mkv":              list,
		"Show_S01 EP05-EP07v2.mkv":        span(1, 5, 7),
		"Show.1x05v2.mkv":                 one(1, 5),
		"Show.Season.1.E05-E02.mkv":       one(1, 5),
		"Show S02 05.mkv":                 one(2, 5),
		"Show S02 - 12.25.mkv":            nil,
		"Show.S01E05-E07.5.mkv":           nil,
		"Metropolis - 1927.mkv":           nil,
		"Show.S01E01.10bit.mkv":           one(1, 1),
		"[Grp] Show S2 - 14v2.1 (BD).mkv": one(2, 14),
	} {
		if got := plain(number.Read(name).Spans); !slices.Equal(got, want) {
			t.Errorf("%s: spans %v, want %v", name, got, want)
		}
	}
	n := number.Read("[CyC] Mushishi 14v2.1 (BD 1080p).mkv")
	if !n.HasAbsolute || n.Absolute.First != 14 || n.Version.N != 2 || n.HasBetween {
		t.Errorf("14v2.1 reads %+v", n)
	}
	n = number.Read("[Kagura] Urusei Yatsura - 031&032 [BDRip].mkv")
	if n.HasAbsolute || !n.HasLoose || n.Loose.First != 31 || n.Loose.Last != 32 {
		t.Errorf("two episodes in one file read %+v", n)
	}
	if n := number.Read(strings.Repeat("S01.", 50000)); !n.Season.Has {
		t.Errorf("a very long name reads %+v", n)
	}
}

// The names are real ones or real notations with the show's name replaced.
func TestSpans(t *testing.T) {
	for name, want := range map[string][]number.Span{
		"Show.S02E05.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv": one(2, 5),
		"show.s2e5.mkv":                                   one(2, 5),
		"TheOfficeS01E05.srt":                             one(1, 5),
		"Show - 01x08 - Title.srt":                        one(1, 8),
		"Show S01 E01.srt":                                one(1, 1),
		"Show.S00E03.Special.mkv":                         one(0, 3),
		"Show.S100E200.srt":                               one(100, 200),
		"Show.S01E01E02.mkv":                              span(1, 1, 2),
		"Show.S01E01-E13.1080p":                           span(1, 1, 13),
		"Show.S01E01-13.1080p":                            span(1, 1, 13),
		"Show.S01E01-E064.mkv":                            span(1, 1, 64),
		"Show.S01E01-1923.mkv":                            one(1, 1),
		"[Grp] Show S2 - 05v2 [1080p].mkv":                one(2, 5),
		"Show 2nd Season - 05.mkv":                        nil,
		"Show S2 [01 ~ 12].mkv":                           span(2, 1, 12),
		"Show Season 2 Episode 7.srt":                     one(2, 7),
		"Show.S01E05.S02E06.mkv":                          {{Season: 1, First: 5, Last: 5}, {Season: 2, First: 6, Last: 6}},
		"Show.S01E05.1080p.x264-E02":                      one(1, 5),
		"Show E01-E02.srt":                                nil,
		"Show.S02.1080p.BluRay-GRP":                       nil,
		"Show.S99999999999999999999E01.mkv":               nil,
		"Film.1999.1920x1080.DTS5.1-GRP":                  nil,
		"stargate.sg-1.e001-002.children.of.the.gods.dvd": nil,
	} {
		if got := plain(number.Read(name).Spans); !slices.Equal(got, want) {
			t.Errorf("%s: spans %v, want %v", name, got, want)
		}
	}
}

func TestSeasonAndPack(t *testing.T) {
	for name, want := range map[string]struct {
		season    int
		has, pack bool
	}{
		"Show.S02.1080p.BluRay-GRP":         {2, true, true},
		"Show Season 3 Complete":            {3, true, true},
		"Show.S00.Specials":                 {0, true, true},
		"Show.S02E05.mkv":                   {2, true, false},
		"Black Sails - 01x08.srt":           {1, true, false},
		"[Grp] Show S2 - 05 [1080p].mkv":    {2, true, false},
		"Show S2 01-12":                     {2, true, false},
		"[Grp] Show - 05 [DTS5.1].mkv":      {0, false, false},
		"Show.1080p.WEB-DL-S3RL":            {0, false, false},
		"Mars2.Show.1080p":                  {0, false, false},
		"Show.S99999999999999999999E01.mkv": {0, false, false},
	} {
		n := number.Read(name)
		if n.Season.N != want.season || n.Season.Has != want.has || n.Pack() != want.pack {
			t.Errorf("%s: season %d (%v), pack %v, want %+v", name, n.Season.N, n.Season.Has, n.Pack(), want)
		}
	}
}

func TestAbsolute(t *testing.T) {
	const none = -1
	for name, want := range map[string]int{
		"[Grp] Show - 26 [1080p].mkv":                                            26,
		"[Grp] Show 100 - 05v2 [ABCD1234]":                                       5,
		"[0x539] One Punch Man - 01 (BD).mkv":                                    1,
		"[CBM]_Monster_-_01_-_Herr_Dr._Tenma_[5CBB3C92].mkv":                     1,
		"Macross Zero - 1 [BDRip 1912x1072].mkv":                                 1,
		"[ZetaRebel] Gundam 00 Second Season - 11 - 00's Voice (BD).mkv":         11,
		"[Alexvgz] Yu-Gi-Oh! 5Ds - 082 - Yusei Fudo - 100% Chance of Defeat.mkv": 82,
		"[WBDP] 03 - The (Moon) Sways by the Poolside [BD].mkv":                  3,
		"[Tsundere] 11 Eyes - OVAv1 [BDRip].mkv":                                 none,
		"[CBM] Monster - 11 - 511 Kinderheim [6C70C4E4].mkv":                     11,
		"[B2E].One_Outs.05v2.x264.[48D97289].mkv":                                5,
		"Dragon.Ball.Z.001.480p.DBox.mkv":                                        1,
		"DB 067 Short NEP (Reconstruction).mkv":                                  67,
		"[QM] Evangelion 2.22 - You Can (Not) Advance (BD).mkv":                  none,
		"Mobile Suit Gundam 0079.mkv":                                            none,
		"Oceans.11.2001.1080p.mkv":                                               none,
		"Gundam 0083 Afterglow of Zeon (1992).mkv":                               none,
		"Gundam 00 A Wakening of the Trailblazer.mkv":                            none,
		"[SCY] Pokemon the Movie 13 - Zoroark (BD).mkv":                          none,
		"[SubsPlease] Baraou no Souretsu - 12.5v2 (1080p).mkv":                   none,
		"[Grp] Perfect Blue 1997 [BD].mkv":                                       none,
		"Mob Psycho 100 05.mkv":                                                  5,
		"Show 02 10 bits.mkv":                                                    2,
		"Show.E05.1080p.WEB-DL.DTS5.1-GRP":                                       5,
		"Show EP07.srt":                                                          7,
		"Fanny.and.Alexander.1982.Episode03":                                     3,
		"Show - 00.mkv":                                                          0,
		"[Grp] Show [01 - 12]":                                                   none,
		"Show.S01E05 - 26.mkv":                                                   none,
		"[Grp] Show S99999999999999999999E01 - 26.mkv":                           none,
		"Film.2024.1080p":                                                        none,
		"Show 2014-06-02.mkv":                                                    none,
		"Movie Vol.1-6 [BD].mkv":                                                 none,
		"Show 99999999999999999999.":                                             none,
	} {
		n := number.Read(name)
		got := none
		if n.HasAbsolute {
			got = n.Absolute.First
		}
		if got != want {
			t.Errorf("%s: absolute %d, want %d", name, got, want)
		}
	}
}

func TestLooseAndLeading(t *testing.T) {
	for name, want := range map[string]number.Span{
		"Show.E01-E12.1080p":            {First: 1, Last: 12},
		"[Grp] Show [01 ~ 12] [1080p]":  {First: 1, Last: 12},
		"Over.The.Garden.Wall.E00.Tome": {},
	} {
		if n := number.Read(name); !n.HasLoose || n.Loose.First != want.First || n.Loose.Last != want.Last {
			t.Errorf("%s: loose %+v (%v), want %+v", name, n.Loose, n.HasLoose, want)
		}
	}
	for _, name := range []string{"Show.S01E01-E12", "[Grp] Show - 05", "Show.S02"} {
		if n := number.Read(name); n.HasLoose {
			t.Errorf("%s: loose %+v, want none", name, n.Loose)
		}
	}
	if n := number.Read("6 - A Golden Crown.srt"); !n.HasLeading || n.Leading != 6 {
		t.Errorf("leading %d (%v), want 6", n.Leading, n.HasLeading)
	}
	for _, name := range []string{"1080p.mkv", "2011 - Film.mkv", "12", "3x05 - Title.srt"} {
		if n := number.Read(name); n.HasLeading {
			t.Errorf("%s: leading %d, want none", name, n.Leading)
		}
	}
}

func TestHasAndMarker(t *testing.T) {
	n := number.Read("Show.S01E03-E05.mkv")
	if !n.Has(1, 3) || !n.Has(1, 4) || !n.Has(1, 5) || n.Has(1, 6) || n.Has(2, 4) {
		t.Errorf("Has reads %v wrongly", n.Spans)
	}
	for name, want := range map[string]int{
		"Show.S01E03.mkv": 5, "TheOfficeS01E05.srt": 9, "Show - 01x08.srt": 7,
		"Show.S99999999999999999999E01.mkv": 5, "[Grp] Show - 26.mkv": -1, "": -1,
	} {
		if got := number.Read(name).Marker; got != want {
			t.Errorf("%s: marker at %d, want %d", name, got, want)
		}
	}
}

func TestPlaces(t *testing.T) {
	cut := func(name string, s number.Span) string { return name[s.From:s.To] }
	for name, want := range map[string]string{
		"Show.S01E01-E13.1080p.mkv":        "S01E01-E13",
		"Show.S01E05v2.mkv":                "S01E05",
		"Show - S01 E05 - Title.mkv":       "S01 E05",
		"[Grp] Show S2 - 05v2 [1080p].mkv": "05",
		"Show - 1x05 - Title.mkv":          "1x05",
		"Show_-_S02_EP24.mkv":              "S02_EP24",
	} {
		n := number.Read(name)
		if len(n.Spans) != 1 || cut(name, n.Spans[0]) != want || n.Spans[0].Marked != (want != "05") {
			t.Errorf("%s: spans %+v, want one at %q", name, n.Spans, want)
		}
	}
	const name = "[Grp]_Show_S2_-_05v2_[1080p].mkv"
	n := number.Read(name)
	if s, v, a := n.Season, n.Version, n.Absolute; name[s.From:s.To] != "S2" || !v.Has || v.N != 2 || name[v.From:v.To] != "v2" || cut(name, a) != "05" {
		t.Errorf("%s: season %+v, version %+v, absolute %+v", name, s, v, a)
	}
	if v := number.Read("Show.S01E00.v3.1080p.mkv").Version; v.N != 3 || !v.Has {
		t.Errorf("a version of its own reads %+v", v)
	}
}

// A recap between two episodes is neither of them.
func TestHalf(t *testing.T) {
	for name, want := range map[string]number.Span{
		"[Pookie] Air Gear - 21.5 [DVDRip x264].mkv":   {First: 21, Last: 21},
		"[Foxtrot] Vinland Saga S2 - 06.5 [BD].mkv":    {Season: 2, First: 6, Last: 6},
		"Yuusha, Yamemasu 13.1 [BD].mkv":               {First: 13, Last: 13},
		"[Raws] Dokyuu Hentai HxEros 07.5 (BDRip).mkv": {First: 7, Last: 7},
		"Show - 12.5v2 (1080p).mkv":                    {First: 12, Last: 12},
	} {
		n := number.Read(name)
		if !n.HasBetween || n.Between.Season != want.Season || n.Between.First != want.First || n.HasAbsolute || len(n.Spans) > 0 || n.Pack() {
			t.Errorf("%s: %+v, want only half %+v", name, n, want)
		}
	}
	if n := number.Read("La.casa.de.papel.S02E13.5.Minutes.Earlier.1080p.mkv"); n.HasBetween || !n.Has(2, 13) {
		t.Errorf("a title that begins with a number reads as a half: %+v", n)
	}
	if n := number.Read("Ghost in the Shell 2.0 (BD).mkv"); n.HasBetween || n.Episode {
		t.Errorf("a title with a point reads %+v", n)
	}
	if n := number.Read("Show.Season.1.E05-E02.mkv"); len(n.Spans) != 1 || n.Spans[0].To-n.Spans[0].From != len("E05") {
		t.Errorf("numbers that go down read %+v", n.Spans)
	}
	if n := number.Read("Show - 05.1080p.mkv"); n.HasBetween || !n.HasAbsolute {
		t.Errorf("a height after the number reads as a half: %+v", n)
	}
}

// Real names whose number counts something else than an episode.
func TestExtra(t *testing.T) {
	for name, want := range map[string]number.Extra{
		"[OZR] The Eminence in Shadow - NCED 01 (v2) (BD 1080p).mkv":     number.Credits,
		"Death Note - Creditless Ending 01 [BDRip].mkv":                  number.Credits,
		"[WBDP] ED - 1 [BD][1080p-FLAC] [35FD6120].mkv":                  number.Credits,
		"[smol] YuruYuri - S02 NCED 01 - 100% Chu (BD 1080p).mkv":        number.Credits,
		"[ANE] Yosuga no Sora - Ep01 Preview (Yorihime ver) [BDRip].mkv": number.Promo,
		"[Grp] Show - PV2 [BD].mkv":                                      number.Promo,
		"[Grp] Show - Menu 03 [BD].mkv":                                  number.Menu,
		"[0x539] One Punch Man - OVA1 (BD 1080p).mkv":                    number.Special,
		"S01NCED1a - Song [BD].mkv":                                      number.Credits,
		"[NCED1] I Want You.mkv":                                         number.Credits,
		"[PV 01] Inazuma Eleven - Ares no Tenbin [2018].mkv":             number.Promo,
		"[tlacatlc6] Ao no Exorcist Vol. 01v2 Omake (BD).mkv":            number.Bonus,
		"sample.mkv":                                                                  number.Sample,
		"Show.S01E01.1080p-GRP.sample.mkv":                                            number.Sample,
		"[sam] One Punch Man S2 - OVA - 01 [BD 1080p].mkv":                            number.Special,
		"[KH] Shomin Sample - 12 - Though I Am Inexperienced.mkv":                     number.Plain,
		"[SubsPlease] Koroshi Ai - 01v2 (1080p) [ED44258C].mkv":                       number.Plain,
		"[ReDone] To Heart - Clean ED Episode 13 (DVD).mkv":                           number.Credits,
		"[Beatrice-Raws] Show (BD menu Vol 1) 01 [BDRip].mkv":                         number.Menu,
		"Show.International.ED.2160p.mkv":                                             number.Credits,
		"Eyecatches.mkv":                                                              number.Bonus,
		"Takt.Op.Destiny.S01E03.1080p.mkv":                                            number.Plain,
		"Todays Menu for the Emiya Family - 03 [1080p].mkv":                           number.Plain,
		"[0x539] One Punch Man - 01 (Dual Audio BD 1080p x264 10bit FLAC) [4908].mkv": number.Plain,
	} {
		n := number.Read(name)
		if n.Extra != want {
			t.Errorf("%s: extra %d, want %d", name, n.Extra, want)
		}
		if want > number.Special && !strings.Contains(name, "S01E01") && (n.HasAbsolute || len(n.Spans) > 0 || n.HasLoose || n.Pack()) {
			t.Errorf("%s: an extra states an episode: %+v", name, n)
		}
	}
}

// What holds for every name, whatever stands in it.
func FuzzRead(f *testing.F) {
	for _, s := range []string{"Show.S01E01-E12.mkv", "[Grp] Show S2 - 05v2 [01 ~ 12]", "1x05 E05 - 3", "Show Season 2 Ep. 5", "6 - a.srt"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		n := number.Read(name)
		for i, s := range n.Spans {
			if s.Season < 0 || s.First < 0 || s.Last < s.First {
				t.Fatalf("%q: span %+v", name, s)
			}
			if i > 0 && s.Season == n.Spans[i-1].Season && s.Last <= n.Spans[i-1].Last {
				t.Fatalf("%q: spans repeat: %v", name, n.Spans)
			}
		}
		if n.Marker < -1 || n.Marker >= len(name) && n.Marker != -1 {
			t.Fatalf("%q: marker at %d", name, n.Marker)
		}
		if len(n.Spans) > 0 && (!n.Episode || n.HasLeading) || n.Marker >= 0 && (n.HasAbsolute || n.HasLoose || !n.Episode) || n.HasBetween && n.HasAbsolute && n.Between.First == n.Absolute.First && n.Between.From == n.Absolute.From || n.Pack() && len(n.Spans) > 0 {
			t.Fatalf("%q: facts contradict each other: %+v", name, n)
		}
		if ascii(name) {
			if up := number.Read(strings.ToUpper(name)); up.Extra == n.Extra && !slices.Equal(up.Spans, n.Spans) || up.Extra == n.Extra && (up.Season != n.Season || up.Absolute != n.Absolute || up.Loose != n.Loose || up.Episode != n.Episode) {
				t.Fatalf("%q: upper case reads %+v, not %+v", name, up, n)
			}
		}
	})
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > 126 })
}
