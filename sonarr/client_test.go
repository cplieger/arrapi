package sonarr

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arrtest"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

// version is one of the two servers: what it is asked with and where its recorded
// answers are.
type version struct {
	name, prefix, dir, files string
}

var (
	four = version{"Sonarr 4", "/api/v3", "sonarr/v4-api-v3/", "includeEpisodeFile=true"}
	five = version{"Sonarr 5", "/api/v5", "sonarr/v5-api-v5/", "includeSubresources=episodeFile"}
)

// both runs f against each server.
func both(t *testing.T, f func(*testing.T, version)) {
	t.Helper()
	for _, v := range []version{four, five} {
		t.Run(v.name, func(t *testing.T) { f(t, v) })
	}
}

// start is a server of version v that has been asked who it is, and a client of it.
func start(t *testing.T, v version) (*Client, *arrtest.Server) {
	t.Helper()
	s := arrtest.New(t)
	serve(t, s, v)
	c := client(t, s.URL)
	if _, err := c.Info(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Sent()
	return c, s
}

// asked are the requests that find out which version answers.
func (v version) asked(then ...string) []string {
	if v == four {
		then = append([]string{"GET /api/v3/system/status"}, then...)
	}
	return append([]string{"GET /api/v5/system/status"}, then...)
}

func serve(t *testing.T, s *arrtest.Server, v version) {
	t.Helper()
	s.On("GET /api/v5/system/status", arrtest.NotFound(t, "sonarr/v4-api-v3/v5-system-status-404"))
	s.On("GET "+v.prefix+"/system/status", arrtest.File(t, v.dir+"system-status.json"))
}

func client(t *testing.T, address string) *Client {
	t.Helper()
	c, err := New(address, masked.NewSecret("test-key"), httpclient.New(10*time.Second), httpclient.WithBaseDelay(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s =\n  %+v\nwant\n  %+v", what, got, want)
	}
}

func wantSent(t *testing.T, s *arrtest.Server, want ...string) {
	t.Helper()
	if got := s.Sent(); !slices.Equal(got, want) {
		t.Errorf("sent\n  %q\nwant\n  %q", got, want)
	}
}

// wantField wants a *rest.AnswerError at field, whose text does not hold what came.
func wantField(t *testing.T, err error, field string) {
	t.Helper()
	if e, ok := errors.AsType[*rest.AnswerError](err); !ok || e.Field != field {
		t.Errorf("err = %v, want a *rest.AnswerError at %q", err, field)
	}
}

func codeGeass(v version) Series {
	s := Series{
		Title: "Code Geass: Lelouch of the Rebellion", OriginalLanguage: "Japanese", TitleSlug: "code-geass-lelouch-of-the-rebellion",
		Order: Order{Type: "official", Official: true},
		AlternateTitles: []string{
			"Code Geass: Lelouch of the Rebellion R2", "Code Geass: Lelouch of the Rebellion", "コードギアス 反逆のルルーシュ",
			"コードギアス 反逆のルルーシュ R2", "Code Geass", "Code Geass R2", "Code Geass S1", "Code Geass S2",
		},
		Tags: []int{}, IDs: ExternalIDs{IMDb: "tt0994314", TVDB: 79525, TMDB: 31724}, ID: 1, Year: 2006, FileCount: 51,
	}
	if v == four {
		return s
	}
	s.OriginalTitle, s.Language, s.Order.Name = "コードギアス 反逆のルルーシュ", "English", "Aired Order"
	s.IDs.AniList = []int{1575, 2904, 12685, 97880}
	const usual = "Code Geass: Lelouch of the Rebellion"
	s.Translations = []Translation{
		{usual, "German"},
		{usual, "English"},
		{usual, "French"},
		{"קוֹד גיאַס: לולוש של המהפכה", "Hebrew"},
		{usual, "Italian"},
		{"コードギアス 反逆のルルーシュ", "Japanese"},
		{"코드 기아스: 반역의 를르슈", "Korean"},
		{usual, "Dutch"},
		{usual, "Polish"},
		{usual, "Portuguese"},
		{"Код Гиасс: Восстание Лелуша", "Russian"},
		{"Code Geass: Hangyaku no Lelouch", "Spanish"},
		{usual + " R2", "Turkish"},
		{"反叛的鲁路修", "Chinese"},
		{"Code Geass 反叛的魯路修", "Chinese"},
		{"Code Geass", "Portuguese"},
		{"Code Geass: Hangyaku no Lelouch", "Arabic"},
		{"Code Geass - Lelouch of the Rebellion", "Swedish"},
	}
	return s
}

func TestRecordedSeries(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/series", arrtest.File(t, v.dir+"series-codegeass.json"))
		s.On("GET "+v.prefix+"/series/1", arrtest.File(t, v.dir+"series-by-id-codegeass.json"))
		s.On("GET "+v.prefix+"/series/9", arrtest.NotFound(t, v.dir+"series-404"))
		all, err := c.Series(t.Context())
		if err != nil || len(all) != 1 {
			t.Fatalf("Series = %+v, %v", all, err)
		}
		same(t, "Series", all[0], codeGeass(v))
		one, found, err := c.SeriesByID(t.Context(), 1)
		if err != nil || !found {
			t.Fatalf("SeriesByID = %t, %v", found, err)
		}
		same(t, "SeriesByID", one, codeGeass(v))
		if gone, found, err := c.SeriesByID(t.Context(), 9); err != nil || found || gone.ID != 0 {
			t.Errorf("SeriesByID of none = %+v, %t, %v", gone, found, err)
		}
	})
}

// TestRecordedEpisodes compares the files of both calls and the two versions with
// each other, and a few of each with what the page of Sonarr shows.
func TestRecordedEpisodes(t *testing.T) {
	read := map[version][]Episode{}
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		episodes, files := "GET "+v.prefix+"/episode?seriesId=1", "GET "+v.prefix+"/episodefile?seriesId=1"
		s.On(episodes, arrtest.File(t, v.dir+"episodes-codegeass.json"))
		s.On(episodes+"&"+v.files, arrtest.File(t, v.dir+"episodes-codegeass-files.json"))
		s.On(files, arrtest.File(t, v.dir+"episodefiles-codegeass.json"))
		plain, err := c.Episodes(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		with, err := c.EpisodesWithFiles(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		list, err := c.EpisodeFiles(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(plain) != 102 || len(with) != 102 || len(list) != 51 {
			t.Fatalf("%d and %d episodes, %d files; want 102, 102 and 51", len(plain), len(with), len(list))
		}
		file := map[int]EpisodeFile{}
		for _, f := range list {
			file[f.ID] = f
		}
		for i, e := range with {
			if e.HasFile != (e.FileID > 0) || e.HasFile != (e.File != nil) {
				t.Errorf("episode %d: HasFile %t, FileID %d, File %v", e.ID, e.HasFile, e.FileID, e.File)
			}
			if e.File != nil {
				same(t, "the file of an episode", *e.File, file[e.FileID])
			}
			e.File = nil
			same(t, "an episode of Episodes", plain[i], e)
		}
		same(t, "file 26", file[26], EpisodeFile{
			MediaInfo:    &arrapi.MediaInfo{VideoCodec: "x264", AudioLanguages: []string{"eng", "jpn", "jpn", "jpn"}},
			Revision:     &arrapi.Revision{Version: 1},
			RelativePath: "Season 02/episode-file-26.mkv", Path: "/tv/folder-1/Season 02/episode-file-26.mkv",
			ReleaseGroup: "group-4", ID: 26, Season: 2, Size: 1042000000,
		})
		want := Episode{
			Title: "The Day a Demon Awakens", AirDate: "2008-04-06", ID: 26, SeriesID: 1, Season: 2, Number: 1,
			Absolute: 27, TVDBID: 359905, FileID: 26, HasFile: true,
		}
		if v == five {
			want.TVDBID = 0 // recorded before its next refresh
		}
		i := slices.IndexFunc(plain, func(e Episode) bool { return e.ID == 26 })
		same(t, "episode 26", plain[i], want)
		read[v] = with
	})
	for i, e := range read[four] {
		e.TVDBID = 0
		same(t, "the same episode of Sonarr 5", read[five][i], e)
	}
}

// TestOrders: the numbers of a series in another order than the aired one say so.
func TestOrders(t *testing.T) {
	for file, want := range map[string]Order{
		"series-firefly.json":      {Type: "dvd", Name: "DVD Order"},
		"series-office.json":       {Type: "alttwo", Name: "Superfan Order"},
		"series-monogatari.json":   {Type: "alternate", Name: "Book Order"},
		"series-haruhi.json":       {Type: "alternate", Name: "2009 Series"},
		"series-swresistance.json": {Type: "alternate", Name: "Disney+ Order"},
	} {
		c, s := start(t, five)
		s.On("GET /api/v5/series", arrtest.File(t, five.dir+file))
		got, err := c.Series(t.Context())
		if err != nil || len(got) != 1 || got[0].Order != want {
			t.Errorf("%s: %+v, %v; want %+v", file, got, err, want)
		}
	}
	const types = `"seasonTypes":[{"name":"Aired Order","type":"official"},{"name":"DVD Order","type":"dvd"},{"name":"Second DVD","type":"dvd"},{"name":"Untyped","type":""}]`
	for text, want := range map[string]Order{
		`"seasonType":"official",` + types:                              {Type: "official", Name: "Aired Order", Official: true},
		`"seasonType":"dvd",` + types:                                   {Type: "dvd", Name: "DVD Order"},
		`"seasonType":"DVD",` + types:                                   {Type: "DVD"},
		`"seasonType":"alttwo",` + types:                                {Type: "alttwo"},
		`"seasonType":"official","seasonTypes":[]`:                      {Type: "official", Official: true},
		`"seasonType":"dvd","seasonTypes":null`:                         {Type: "dvd"},
		`"seasonType":"dvd"`:                                            {Type: "dvd"},
		`"seasonType":"",` + types:                                      {}, // not known is never the aired one
		`"seasonType":null,` + types:                                    {},
		types:                                                           {},
		`"seasonType":"dvd","seasonTypes":[{"name":null,"type":"dvd"}]`: {Type: "dvd"},
	} {
		c, s := start(t, five)
		s.On("GET /api/v5/series/7", arrtest.OK(`{"id":7,`+text+`}`))
		if got, _, err := c.SeriesByID(t.Context(), 7); err != nil || got.Order != want {
			t.Errorf("%s: %+v, %v; want %+v", text, got.Order, err, want)
		}
	}
}

// In DVD order the pilot "Serenity", aired in December, is S01E01, and "The Train
// Job", aired first, is S01E02.
func TestTheNumbersAreThoseOfTheOrder(t *testing.T) {
	c, s := start(t, five)
	s.On("GET /api/v5/episode?seriesId=5", arrtest.File(t, five.dir+"episodes-firefly.json"))
	s.On("GET /api/v5/episodefile?seriesId=2", arrtest.File(t, five.dir+"episodefiles-firefly.json"))
	episodes, err := c.Episodes(t.Context(), 5)
	if err != nil {
		t.Fatal(err)
	}
	files, err := c.EpisodeFiles(t.Context(), 2)
	if err != nil || len(files) != 14 {
		t.Fatalf("%d files, %v; want 14", len(files), err)
	}
	at := map[string]string{}
	for _, e := range episodes {
		at[fmt.Sprintf("S%02dE%02d", e.Season, e.Number)] = e.Title + " " + e.AirDate
		if e.Absolute != 0 {
			t.Errorf("%s has the absolute number %d", e.Title, e.Absolute)
		}
	}
	for number, want := range map[string]string{
		"S01E01": "Serenity 2002-12-20", "S01E02": "The Train Job 2002-09-20", "S01E14": "Objects in Space 2002-12-13", "S00E01": "Serenity 2005-09-03",
	} {
		if at[number] != want {
			t.Errorf("%s = %q, want %q", number, at[number], want)
		}
	}
}

// TestSonarr5OverTheOldAPI: after an update Sonarr 5 goes on answering over /api/v3,
// where the numbers of any order look like the aired ones. The first list tells.
func TestSonarr5OverTheOldAPI(t *testing.T) {
	c, s := start(t, four)
	serve(t, s, five)
	s.On("GET /api/v3/series", arrtest.File(t, five.dir+"series-firefly.json"))
	s.On("GET /api/v5/series", arrtest.File(t, five.dir+"series-firefly.json"))
	got, err := c.Series(t.Context())
	wantField(t, err, "/[]/seasonType")
	if got != nil {
		t.Errorf("Series = %+v beside its error", got)
	}
	if got, err := c.Series(t.Context()); err != nil || len(got) != 1 || got[0].Order.Official {
		t.Errorf("the next call = %+v, %v; want the DVD order", got, err)
	}
	wantSent(t, s, "GET /api/v3/series", "GET /api/v5/system/status", "GET /api/v5/series")
}

// TestEveryField reads answers with everything the servers write, beside what is
// read here.
func TestEveryField(t *testing.T) {
	series := Series{
		Title: "Example Show", OriginalLanguage: "Japanese", TitleSlug: "example-show", Folder: "/tv/example-show", Order: Order{Type: "official", Official: true},
		AlternateTitles: []string{"Example Alt", "Second Alt"}, Tags: []int{3, 1},
		IDs: ExternalIDs{IMDb: "tt0000004", TVDB: 900001, TMDB: 800003}, ID: 41, Year: 2011, FileCount: 12,
	}
	file := EpisodeFile{
		MediaInfo:    &arrapi.MediaInfo{VideoCodec: "x265", AudioLanguages: []string{"jpn", "eng", "jpn"}},
		Revision:     &arrapi.Revision{Version: 2, IsRepack: true},
		RelativePath: "Season 01/Example Show - S01E02.mkv", Path: "/tv/example-show/Season 01/Example Show - S01E02.mkv",
		SceneName: "Example.Show.S01E02.1080p.BluRay-GRP", ReleaseGroup: "GRP", ID: 55, Season: 1, Size: 7340032001,
	}
	episode := Episode{
		File: &file, Title: "The Second One", AirDate: "2011-04-10", ID: 301, SeriesID: 41, Season: 1, Number: 2,
		Absolute: 14, TVDBID: 700101, FileID: 55, HasFile: true,
	}
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		wantSeries, body, episodeBody := series, v4SeriesBody, v4EpisodeBody
		if v == five {
			body, episodeBody = v5SeriesBody, v5EpisodeBody
			wantSeries.OriginalTitle, wantSeries.Language = "Rei no Shou", "English"
			wantSeries.Order = Order{Type: "dvd", Name: "DVD Order"}
			wantSeries.Translations = []Translation{{"Rei no Shou", "Japanese"}, {"Beispielserie", "German"}}
			wantSeries.IDs.AniList = []int{15, 3004, 97001}
		}
		s.On("GET "+v.prefix+"/series/41", arrtest.OK(body))
		s.On("GET "+v.prefix+"/episode?seriesId=41&"+v.files, arrtest.OK("["+episodeBody+"]"))
		got, _, err := c.SeriesByID(t.Context(), 41)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "the series", got, wantSeries)
		episodes, err := c.EpisodesWithFiles(t.Context(), 41)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "the episodes", episodes, []Episode{episode})
	})
}

// TestWhatIsMissingStaysEmpty: a series that lost its number at TheTVDB is still
// there, with 0.
func TestWhatIsMissingStaysEmpty(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/series", arrtest.OK(`[{"id":7,"title":"Bare","originalLanguage":null,"language":null,"originalTitle":null,
			"seasonType":null,"seasonTypes":null,"translations":null,"alternateTitles":null,"tags":null,"aniListIds":null,
			"statistics":null,"imdbId":null,"titleSlug":null,"tvdbId":0,"tmdbId":0,"year":0}]`))
		s.On("GET "+v.prefix+"/episodefile?seriesId=7", arrtest.OK(`[{"id":3,"path":"/tv/x.mkv","quality":null,"mediaInfo":null,"sceneName":null},
			{"id":4,"path":"/tv/y.mkv","quality":{"quality":{"id":1},"revision":null},"mediaInfo":{"videoCodec":null}}]`))
		want := Series{Title: "Bare", ID: 7}
		if v == four {
			want.Order = Order{Type: "official", Official: true}
		}
		got, err := c.Series(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		same(t, "Series", got, []Series{want})
		files, err := c.EpisodeFiles(t.Context(), 7)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "EpisodeFiles", files, []EpisodeFile{{ID: 3, Path: "/tv/x.mkv"}, {ID: 4, Path: "/tv/y.mkv", MediaInfo: &arrapi.MediaInfo{}}})
	})
}

// lists are the calls that read a list, and the row field each cannot do without.
func lists(c *Client, ctx context.Context) map[string]struct {
	read func() (int, error)
	need string
} {
	type list = struct {
		read func() (int, error)
		need string
	}
	return map[string]list{
		"/series":                 {func() (int, error) { v, err := c.Series(ctx); return len(v), err }, "id"},
		"/episode?seriesId=1":     {func() (int, error) { v, err := c.Episodes(ctx, 1); return len(v), err }, "id"},
		"/episodefile?seriesId=1": {func() (int, error) { v, err := c.EpisodeFiles(ctx, 1); return len(v), err }, "id"},
		"/history/since?date=1970-01-01T00:00:00Z": {func() (int, error) { v, err := c.HistorySince(ctx, time.Unix(0, 0)); return len(v), err }, "id"},
		"/history/series?seriesId=1":               {func() (int, error) { v, err := c.HistoryForSeries(ctx, 1); return len(v), err }, "id"},
		"/queue/details":                           {func() (int, error) { v, err := c.Queue(ctx); return len(v), err }, ""},
		"/tag":                                     {func() (int, error) { v, err := c.Tags(ctx); return len(v), err }, "id"},
		"/rootfolder":                              {func() (int, error) { v, err := c.RootFolders(ctx); return len(v), err }, "path"},
		"/release?episodeId=1":                     {func() (int, error) { v, err := c.EpisodeReleases(ctx, 1); return len(v), err }, ""},
	}
}

// TestNothingLooksLikeAnEmptyList: only an empty list is one.
func TestNothingLooksLikeAnEmptyList(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		for route, l := range lists(c, t.Context()) {
			s.On("GET "+v.prefix+route, arrtest.OK("[]"))
			if n, err := l.read(); n != 0 || err != nil {
				t.Errorf("%s, empty: %d, %v", route, n, err)
			}
			answers := []string{`null`, `[null]`, `{}`, `""`, ``, `<html>`, `[`}
			if l.need != "" {
				answers = append(answers, `[{"title":"x"}]`)
			}
			for _, body := range answers {
				s.On("GET "+v.prefix+route, arrtest.OK(body))
				n, err := l.read()
				if _, ok := errors.AsType[*rest.AnswerError](err); !ok || n != 0 {
					t.Errorf("%s, %s: %d, %v; want a *rest.AnswerError", route, body, n, err)
				}
			}
			if l.need != "" {
				s.On("GET "+v.prefix+route, arrtest.OK(`[{"title":"x"}]`))
				_, err := l.read()
				wantField(t, err, "/[]/"+l.need)
			}
		}
	})
}

// TestNullInAList would read as tag 0 or as an episode without a number.
func TestNullInAList(t *testing.T) {
	c, s := start(t, five)
	for list, field := range map[string]string{
		`"tags":[3,null]`: "/tags", `"aniListIds":[null]`: "/aniListIds", `"alternateTitles":[null]`: "/alternateTitles",
		`"translations":[null]`: "/translations", `"seasonTypes":[null]`: "/seasonTypes",
	} {
		s.On("GET /api/v5/series/1", arrtest.OK(`{"id":1,`+list+`}`))
		_, _, err := c.SeriesByID(t.Context(), 1)
		wantField(t, err, field)
	}
	for body, field := range map[string]string{
		`[{"id":1,"episodeFile":{"id":2}}]`:                             "/[]/episodeFile/path",
		`[{"id":1,"episodeFile":{"path":"/x"}}]`:                        "/[]/episodeFile/id",
		`[{"id":1,"seasonNumber":"secret"}]`:                            "/[]/seasonNumber",
		`[{"id":1,"episodeFile":{"id":2,"path":"/x","size":"secret"}}]`: "/[]/episodeFile/size",
	} {
		s.On("GET /api/v5/episode?seriesId=1&"+five.files, arrtest.OK(body))
		_, err := c.EpisodesWithFiles(t.Context(), 1)
		wantField(t, err, field)
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%v holds the answer", err)
		}
	}
}

func recordedHistory(v version) []HistoryRecord {
	at := func(h int) time.Time { return time.Date(2001, 1, 1, h, 0, 0, 0, time.UTC) }
	records := []HistoryRecord{
		{Date: at(0), EventType: EventGrabbed, ID: 1, SeriesID: 3, EpisodeID: 104, DownloadID: "download-1", SourceTitle: "release-7", GUID: "guid-1", Indexer: "indexer-1", InfoURL: "infourl-1"},
		{Date: at(1), EventType: EventDownloadImported, ID: 2, SeriesID: 3, EpisodeID: 104, DownloadID: "download-1", SourceTitle: "release-6"},
		{Date: at(2), EventType: EventGrabbed, ID: 3, SeriesID: 3, EpisodeID: 104, DownloadID: "download-2", SourceTitle: "release-5", GUID: "guid-2", Indexer: "indexer-3", InfoURL: "infourl-2"},
		{Date: at(3), EventType: EventFileDeleted, ID: 4, SeriesID: 3, EpisodeID: 104, SourceTitle: "release-2"},
		{Date: at(3), EventType: EventDownloadImported, ID: 5, SeriesID: 3, EpisodeID: 104, DownloadID: "download-2", SourceTitle: "release-5"},
		{Date: at(4), EventType: EventGrabbed, ID: 6, SeriesID: 4, EpisodeID: 103, DownloadID: "download-3", SourceTitle: "release-3", GUID: "guid-3", Indexer: "indexer-2", InfoURL: "infourl-3"},
		{Date: at(5), EventType: EventDownloadImported, ID: 7, SeriesID: 4, EpisodeID: 103, DownloadID: "download-3", SourceTitle: "release-4"},
	}
	if v == four {
		return append(records, HistoryRecord{Date: at(6), EventType: EventGrabbed, ID: 8, SeriesID: 2, EpisodeID: 105, DownloadID: "download-4", SourceTitle: "release-8", GUID: "guid-4", Indexer: "indexer-2", InfoURL: "infourl-4"})
	}
	return append(records, HistoryRecord{Date: at(7), EventType: EventFileRenamed, ID: 9, SeriesID: 7, EpisodeID: 123, SourceTitle: "release-1"})
}

func TestHistory(t *testing.T) {
	since := time.Date(2001, 1, 1, 1, 0, 0, 999_000_000, time.FixedZone("", 3600)) // sent in UTC, to the second
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/history/since?date=2001-01-01T00:00:00Z", arrtest.File(t, v.dir+"history-since.json"))
		s.On("GET "+v.prefix+"/history/series?seriesId=3", arrtest.File(t, v.dir+"history-since.json"))
		s.On("GET "+v.prefix+"/history/series?seriesId=9", arrtest.Answer{Status: 404, Body: `{"message":"NotFound"}`})
		all, err := c.HistorySince(t.Context(), since)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "HistorySince", all, recordedHistory(v))
		of, err := c.HistoryForSeries(t.Context(), 3, EventFileDeleted, EventGrabbed)
		if err != nil {
			t.Fatal(err)
		}
		want := slices.DeleteFunc(recordedHistory(v), func(r HistoryRecord) bool {
			return r.EventType != EventFileDeleted && r.EventType != EventGrabbed
		})
		same(t, "HistoryForSeries of two events", of, want)
		if got, err := c.HistoryForSeries(t.Context(), 9); got != nil || !isStatus(err, 404) {
			t.Errorf("the history of no series = %v, %v; want a 404", got, err)
		}
	})
}

func isStatus(err error, code int) bool {
	e, ok := errors.AsType[*httpclient.StatusError](err)
	return ok && e.Code == code
}

func TestEvents(t *testing.T) {
	c, s := start(t, five)
	s.On("GET /api/v5/history/series?seriesId=1", arrtest.OK(`[{"id":1,"eventType":"somethingNew"},{"id":2,"eventType":9},{"id":3,"eventType":null},{"id":4},
		{"id":5,"eventType":"Grabbed"},{"id":6,"eventType":"movieFileDeleted"},{"id":7,"eventType":"downloadFailed","data":{"message":"why","indexer":"A"}},
		{"id":8,"eventType":"grabbed","data":null}]`))
	all, err := c.HistoryForSeries(t.Context(), 1)
	if err != nil || len(all) != 8 {
		t.Fatalf("%d records, %v; an unknown event must not cost one", len(all), err)
	}
	for _, r := range all[:6] {
		if r.EventType != 0 {
			t.Errorf("record %d is %v, want one not known", r.ID, r.EventType)
		}
	}
	if r := all[6]; r.EventType != EventDownloadFailed || r.Message != "why" || r.Indexer != "A" {
		t.Errorf("the failed download = %+v", r)
	}
	if none, err := c.HistoryForSeries(t.Context(), 1, EventType(0)); err != nil || len(none) != 0 {
		t.Errorf("EventType(0) = %v, %v; want nothing", none, err)
	}
	for e, want := range map[EventType]string{EventGrabbed: "grabbed", EventFolderImported: "seriesFolderImported", 0: "EventType(0)", 8: "EventType(8)", -1: "EventType(-1)"} {
		if e.String() != want {
			t.Errorf("%d = %q, want %q", int(e), e, want)
		}
	}
}

func TestRecordedTagsAndRootFolders(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/tag", arrtest.File(t, v.dir+"tags.json"))
		s.On("GET "+v.prefix+"/rootfolder", arrtest.File(t, v.dir+"rootfolders.json"))
		tags, err := c.Tags(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		same(t, "Tags", tags, []arrapi.Tag{{Label: "tag-1", ID: 1}, {Label: "tag-2", ID: 4}, {Label: "tag-3", ID: 2}, {Label: "tag-4", ID: 3}})
		folders, err := c.RootFolders(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		same(t, "RootFolders", folders, []string{"/tv/root-2", "/tv/root-1"})
	})
}

// TestQueue: Sonarr 4 writes one row per episode with episodeId and sizeleft, Sonarr 5
// one per download with episodeIds and sizeLeft.
func TestQueue(t *testing.T) {
	const pack = `"title":"Code.Geass.S02","downloadId":"qbit_9","downloadClient":"qBittorrent","trackedDownloadState":"downloading","seriesId":41,"size":3e9,`
	const blocked = `"title":"Code.Geass.S01E02","downloadId":"SAB_2","downloadClient":"SABnzbd","trackedDownloadState":"importBlocked","seriesId":41,"size":700000000.4,
		"statusMessages":[{"title":"Code.Geass.S01E02.mkv","messages":["Not an upgrade","Sample"]}],`
	const held, unknown = `"title":"Held","trackedDownloadState":null,"statusMessages":[],"seriesId":41,"size":-1,`, `"title":"Unknown","downloadId":"qbit_9","downloadClient":"other","trackedDownloadState":7,"seriesId":null,"size":1e20,`
	bodies := map[version]string{
		four: `[{` + pack + `"episodeId":421,"sizeleft":1e9},{` + blocked + `"episodeId":412,"sizeleft":0},{` + pack + `"episodeId":422,"sizeleft":1e9},
			{` + pack + `"episodeId":422,"sizeleft":1e9},{` + held + `"episodeId":413},{` + held + `"episodeId":414},{` + unknown + `"episodeId":null}]`,
		five: `[{` + pack + `"episodeIds":[421,422],"sizeLeft":1e9},{` + blocked + `"episodeIds":[412],"sizeLeft":0},{` + held + `"episodeIds":[413]},
			{` + held + `"episodeIds":[414]},{` + unknown + `"episodeIds":[]}]`,
	}
	want := []QueueItem{
		{Title: "Code.Geass.S02", DownloadID: "qbit_9", DownloadClient: "qBittorrent", State: arrapi.DownloadDownloading, EpisodeIDs: []int{421, 422}, SeriesID: 41, Size: 3e9, SizeLeft: 1e9},
		{
			Title: "Code.Geass.S01E02", DownloadID: "SAB_2", DownloadClient: "SABnzbd", State: arrapi.DownloadImportBlocked, EpisodeIDs: []int{412}, SeriesID: 41, Size: 7e8,
			Messages: []arrapi.StatusMessage{{Title: "Code.Geass.S01E02.mkv", Messages: []string{"Not an upgrade", "Sample"}}},
		},
		{Title: "Held", EpisodeIDs: []int{413}, SeriesID: 41},
		{Title: "Held", EpisodeIDs: []int{414}, SeriesID: 41},
		{Title: "Unknown", DownloadID: "qbit_9", DownloadClient: "other", Size: 1<<63 - 1},
	}
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/queue/details", arrtest.OK(bodies[v]), arrtest.File(t, v.dir+"queue.json"))
		got, err := c.Queue(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			if len(got[i].EpisodeIDs) == 0 {
				got[i].EpisodeIDs = nil
			}
		}
		same(t, "Queue", got, want)
		if got, err := c.Queue(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("the recorded queue = %v, %v; want none", got, err)
		}
	})
}

// TestReleases reads answers built from Sonarr's ReleaseResource, since a recorded
// search would count at the indexers. A download link must appear nowhere.
func TestReleases(t *testing.T) {
	want := []Release{
		{
			GUID: "g-1", Indexer: "indexer-1", Title: "Code.Geass.S01.1080p.BluRay.x264-GRP", Quality: "Bluray-1080p", InfoHash: "hash-1", InfoURL: "info-1",
			MappedEpisodes: []ReleaseEpisode{{ID: 411, SeasonNumber: 1, EpisodeNumber: 1, Absolute: 1}, {ID: 412, SeasonNumber: 1, EpisodeNumber: 2, Absolute: 2}},
			Size:           1_001_000_000, IndexerID: 3, MappedSeriesID: 41, Approved: true,
		},
		{
			GUID: "g-2", Indexer: "indexer-2", Title: "Code.Geass.S01E01.720p.HDTV.x264-OTHER", Quality: "HDTV-720p",
			Rejections:     []string{"Quality not wanted in profile", "Not an upgrade for existing episode file(s)"},
			MappedEpisodes: []ReleaseEpisode{{ID: 411, SeasonNumber: 1, EpisodeNumber: 1}},
			Size:           1_002_000_000, IndexerID: 4, MappedSeriesID: 41, Rejected: true,
		},
		{
			GUID: "g-3", Indexer: "indexer-1", Title: "Unknown.Show.S01E01.1080p.WEB-DL", Quality: "WEBDL-1080p", InfoHash: "hash-3",
			Rejections: []string{"Waiting for better quality release"}, IndexerID: 3, TemporarilyRejected: true,
		},
	}
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		season, episode := "GET "+v.prefix+"/release?seriesId=41&seasonNumber=0", "GET "+v.prefix+"/release?episodeId=7"
		built := arrtest.File(t, "built/"+v.dir+"releases.json")
		s.On(season, built)
		s.On(episode, built, arrtest.Answer{Status: 500}, built)
		if n := strings.Count(built.Body, "LINKSECRET"); n < 4 {
			t.Fatalf("the answer has %d links", n)
		}
		for _, search := range []func() ([]Release, error){
			func() ([]Release, error) { return c.SeasonReleases(t.Context(), 41, 0) },
			func() ([]Release, error) { return c.EpisodeReleases(t.Context(), 7) },
		} {
			got, err := search()
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				if len(got[i].Rejections) == 0 {
					got[i].Rejections = nil
				}
			}
			same(t, "the releases", got, want)
			if b, err := json.Marshal(got); err != nil || strings.Contains(string(b), "LINKSECRET") {
				t.Errorf("a download link in %s, %v", b, err)
			}
		}
		s.Sent()
		if _, err := c.EpisodeReleases(t.Context(), 7); !isStatus(err, 500) {
			t.Errorf("err = %v, want the 500", err)
		}
		wantSent(t, s, v.asked(episode)...) // once: each search counts at the indexers
	})
}

// Sonarr 5 may leave out what it read from the title and what it thinks of it.
func TestReleaseOfSonarr5WithNullParts(t *testing.T) {
	c, s := start(t, five)
	s.On("GET /api/v5/release?episodeId=7", arrtest.OK(`[{"parsedInfo":null,"release":{"guid":"g-9","indexerId":2},"decision":null}]`))
	got, err := c.EpisodeReleases(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "the release", got, []Release{{GUID: "g-9", IndexerID: 2, Rejections: []string{}}})
}

func TestPosterRescanAndGrabGoToTheRightAPI(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/mediacover/41/poster.jpg", arrtest.OK("\xff\xd8\xff"))
		s.On("POST "+v.prefix+"/command", arrtest.Answer{Status: 201, Body: `{"id":1}`})
		s.On("POST "+v.prefix+"/release", arrtest.OK(`{"guid":"g-1","indexerId":3}`))
		if got, found, err := c.Poster(t.Context(), 41); err != nil || !found || got.ContentType != "image/jpeg" {
			t.Errorf("Poster = %+v, %t, %v", got, found, err)
		}
		if err := c.RescanSeries(t.Context(), 41); err != nil {
			t.Error(err)
		}
		if err := c.Grab(t.Context(), "g-1", 3); err != nil {
			t.Error(err)
		}
		want := []string{"GET " + v.prefix + "/mediacover/41/poster.jpg", "POST " + v.prefix + "/command"}
		wantSent(t, s, append(want, v.asked("POST "+v.prefix+"/release")...)...)
	})
}

// TestBadArgumentsAreNotSent: 0 is what an app has that does not know the id, and
// Sonarr answers some of these with everything or nothing.
func TestBadArgumentsAreNotSent(t *testing.T) {
	s := arrtest.New(t)
	c := client(t, s.URL)
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"SeriesByID":           func() error { _, _, err := c.SeriesByID(ctx, 0); return err },
		"Episodes":             func() error { _, err := c.Episodes(ctx, 0); return err },
		"EpisodesWithFiles":    func() error { _, err := c.EpisodesWithFiles(ctx, -1); return err },
		"EpisodeFiles":         func() error { _, err := c.EpisodeFiles(ctx, 0); return err },
		"HistoryForSeries":     func() error { _, err := c.HistoryForSeries(ctx, 0); return err },
		"Poster":               func() error { _, _, err := c.Poster(ctx, 0); return err },
		"RescanSeries":         func() error { return c.RescanSeries(ctx, 0) },
		"SeasonReleases":       func() error { _, err := c.SeasonReleases(ctx, 0, 1); return err },
		"SeasonReleases of -1": func() error { _, err := c.SeasonReleases(ctx, 1, -1); return err },
		"EpisodeReleases":      func() error { _, err := c.EpisodeReleases(ctx, 0); return err },
		"Grab":                 func() error { return c.Grab(ctx, "", 1) },
	} {
		if err := call(); !errors.Is(err, arrapi.ErrArgument) {
			t.Errorf("%s: %v, want ErrArgument", name, err)
		}
	}
	wantSent(t, s)
}

func TestNew(t *testing.T) {
	for address, want := range map[string]bool{"http://192.0.2.10:8989": true, "https://192.0.2.10:8989": false, "http://sonarr:8989/sonarr": false} {
		if got := client(t, address).Unencrypted(); got != want {
			t.Errorf("%s: %t, want %t", address, got, want)
		}
	}
	if c, err := New("sonarr:8989", masked.NewSecret("k"), http.DefaultClient); c != nil || !errors.Is(err, rest.ErrAddress) {
		t.Errorf("New = %v, %v; want ErrAddress", c, err)
	}
	c := client(t, "http://sonarr:8989")
	if text := fmt.Sprintf("%v %+v %#v", c, c, *c); strings.Contains(text, "test-key") {
		t.Errorf("a printed Client shows the key: %s", text)
	}
	if got := (&Series{TitleSlug: "the-show"}).WebURL("https://s.example/sonarr/"); got != "https://s.example/sonarr/series/the-show" {
		t.Errorf("WebURL = %q", got)
	}
}

// TestAnswersForAnotherSeries: a path of the wrong series would put a subtitle beside
// the wrong video.
func TestAnswersForAnotherSeries(t *testing.T) {
	both(t, func(t *testing.T, v version) {
		c, s := start(t, v)
		s.On("GET "+v.prefix+"/episode?seriesId=41", arrtest.OK(`[{"id":1,"seriesId":42}]`))
		_, err := c.Episodes(t.Context(), 41)
		wantField(t, err, "/[]/seriesId")
		s.On("GET "+v.prefix+"/episode?seriesId=41&"+v.files, arrtest.OK(`[{"id":1,"seriesId":41,"episodeFileId":5,"episodeFile":{"id":6,"path":"/tv/x.mkv"}}]`))
		_, err = c.EpisodesWithFiles(t.Context(), 41)
		wantField(t, err, "/[]/episodeFile/id")
	})
}

// TestAVersionThatDoesNotFitItsAPI: a proxy that changes the path.
func TestAVersionThatDoesNotFitItsAPI(t *testing.T) {
	s := arrtest.New(t)
	s.On("GET /api/v5/system/status", arrtest.OK(`{"appName":"Sonarr","version":"4.0.20.3014"}`))
	_, err := client(t, s.URL).Info(t.Context())
	wantField(t, err, "/version")
}
