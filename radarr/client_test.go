package radarr

import (
	"encoding/json/v2"
	"errors"
	"fmt"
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

const recorded = "radarr/api-v3/"

// start is a server that has been asked who it is, and a client of it.
func start(t *testing.T) (*Client, *arrtest.Server) {
	t.Helper()
	s := arrtest.New(t)
	s.On("GET /api/v3/system/status", arrtest.File(t, recorded+"system-status.json"))
	c := client(t, s.URL)
	if info, err := c.Info(t.Context()); err != nil || info.Version != "6.4.4.10685" || info.API != arrapi.APIv3 {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	s.Sent()
	return c, s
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

func isStatus(err error, code int) bool {
	e, ok := errors.AsType[*httpclient.StatusError](err)
	return ok && e.Code == code
}

func TestRecordedMovies(t *testing.T) {
	want := []Movie{
		{
			File: &MovieFile{
				MediaInfo: &arrapi.MediaInfo{VideoCodec: "x264", AudioLanguages: []string{"fin"}}, Revision: &arrapi.Revision{Version: 1},
				RelativePath: "movie-file-1.mkv", Path: "/movies/folder-1/movie-file-1.mkv", SceneName: "scene-1", ReleaseGroup: "group-1",
				ID: 1, Size: 1000000000,
			},
			Title: "Ariel", OriginalLanguage: "Finnish", IDs: ExternalIDs{IMDb: "tt0094675", TMDB: 2},
			AlternateTitles: []string{"아리엘", "Mayonaka no Niji", "Ariel - Abgebrannt in Helsinki"}, Tags: []int{1}, ID: 3, Year: 1988, HasFile: true,
		},
		{Title: "Enemies of Happiness", OriginalLanguage: "English", IDs: ExternalIDs{IMDb: "tt0924122", TMDB: 121255}, Tags: []int{1}, ID: 4, Year: 2006},
	}
	c, s := start(t)
	s.On("GET /api/v3/movie", arrtest.File(t, recorded+"movies.json"))
	s.On("GET /api/v3/movie/3", arrtest.File(t, recorded+"movie-withfile.json"))
	s.On("GET /api/v3/movie/4", arrtest.File(t, recorded+"movie-nofile.json"))
	s.On("GET /api/v3/movie/9", arrtest.Status(404))
	got, err := c.Movies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	same(t, "Movies", got, want)
	for _, w := range want {
		one, found, err := c.MovieByID(t.Context(), w.ID)
		if err != nil || !found {
			t.Fatalf("MovieByID(%d) = %t, %v", w.ID, found, err)
		}
		same(t, "MovieByID", one, w)
	}
	if gone, found, err := c.MovieByID(t.Context(), 9); err != nil || found || gone.ID != 0 {
		t.Errorf("MovieByID of none = %+v, %t, %v", gone, found, err)
	}
}

// TestEveryField reads an answer with everything Radarr writes, beside what is read
// here.
func TestEveryField(t *testing.T) {
	c, s := start(t)
	s.On("GET /api/v3/movie/41", arrtest.OK(movieBody))
	got, _, err := c.MovieByID(t.Context(), 41)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "the movie", got, Movie{
		File: &MovieFile{
			MediaInfo: &arrapi.MediaInfo{VideoCodec: "x265", AudioLanguages: []string{"jpn", "eng", "jpn"}}, Revision: &arrapi.Revision{Version: 2, IsRepack: true},
			RelativePath: "Example Movie (2011).mkv", Path: "/movies/Example Movie (2011)/Example Movie (2011).mkv",
			SceneName: "Example.Movie.2011.1080p.BluRay-GRP", ReleaseGroup: "GRP", ID: 55, Size: 7340032001,
		},
		Title: "Example Movie", Folder: "/movies/Example Movie (2011)", OriginalLanguage: "Japanese", IDs: ExternalIDs{IMDb: "tt0000004", TMDB: 800003},
		AlternateTitles: []string{"Example Alt", "Second Alt"}, Tags: []int{3, 1}, ID: 41, Year: 2011, HasFile: true,
	})
}

// TestWhatIsMissingStaysEmpty: a movie without its TMDB number is still there, and one
// Radarr says has a file is not without one because the file did not come.
func TestWhatIsMissingStaysEmpty(t *testing.T) {
	c, s := start(t)
	s.On("GET /api/v3/movie", arrtest.OK(`[{"id":7,"title":"Bare","originalLanguage":null,"alternateTitles":null,"tags":null,"movieFile":null,
		"hasFile":null,"imdbId":null,"tmdbId":0,"year":0},{"id":8,"hasFile":true}]`))
	got, err := c.Movies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	same(t, "Movies", got, []Movie{{Title: "Bare", ID: 7}, {ID: 8, HasFile: true}})
}

// TestNothingLooksLikeAnEmptyList: only an empty list is one.
func TestNothingLooksLikeAnEmptyList(t *testing.T) {
	c, s := start(t)
	ctx := t.Context()
	for route, read := range map[string]func() (int, error){
		"/movie": func() (int, error) { v, err := c.Movies(ctx); return len(v), err },
		"/history/since?date=1970-01-01T00:00:00Z": func() (int, error) { v, err := c.HistorySince(ctx, time.Unix(0, 0)); return len(v), err },
		"/history/movie?movieId=1":                 func() (int, error) { v, err := c.HistoryForMovie(ctx, 1); return len(v), err },
		"/queue/details":                           func() (int, error) { v, err := c.Queue(ctx); return len(v), err },
		"/release?movieId=1":                       func() (int, error) { v, err := c.MovieReleases(ctx, 1); return len(v), err },
	} {
		s.On("GET /api/v3"+route, arrtest.OK("[]"))
		if n, err := read(); n != 0 || err != nil {
			t.Errorf("%s, empty: %d, %v", route, n, err)
		}
		for _, body := range []string{`null`, `[null]`, `{}`, ``, `<html>`} {
			s.On("GET /api/v3"+route, arrtest.OK(body))
			if n, err := read(); n != 0 || !unusable(err) {
				t.Errorf("%s, %s: %d, %v; want a *rest.AnswerError", route, body, n, err)
			}
		}
	}
	for body, field := range map[string]string{
		`[{"title":"x","tmdbId":5}]`:           "/[]/id",
		`[{"id":1,"movieFile":{"id":2}}]`:      "/[]/movieFile/path",
		`[{"id":1,"movieFile":{"path":"/x"}}]`: "/[]/movieFile/id",
		`[{"id":1,"tags":[1,null]}]`:           "/[]/tags",
		`[{"id":1,"alternateTitles":[null]}]`:  "/[]/alternateTitles",
		`[{"id":1,"tmdbId":"secret"}]`:         "/[]/tmdbId",
	} {
		s.On("GET /api/v3/movie", arrtest.OK(body))
		_, err := c.Movies(ctx)
		if e, ok := errors.AsType[*rest.AnswerError](err); !ok || e.Field != field || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v, want a *rest.AnswerError at %s without the value", body, err, field)
		}
	}
}

func unusable(err error) bool { _, ok := errors.AsType[*rest.AnswerError](err); return ok }

func TestRecordedHistory(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2001, 1, 1, h, 0, 0, 0, time.UTC) }
	want := []HistoryRecord{
		{Date: at(0), EventType: EventGrabbed, ID: 1, MovieID: 2, DownloadID: "download-2", SourceTitle: "release-7", GUID: "guid-1", Indexer: "indexer-2", InfoURL: "infourl-2"},
		{Date: at(1), EventType: EventFileDeleted, ID: 2, MovieID: 2, SourceTitle: "release-2"},
		{Date: at(1), EventType: EventDownloadImported, ID: 3, MovieID: 2, DownloadID: "download-2", SourceTitle: "release-6"},
		{Date: at(2), EventType: EventGrabbed, ID: 4, MovieID: 5, DownloadID: "download-3", SourceTitle: "release-4", GUID: "guid-3", Indexer: "indexer-3", InfoURL: "infourl-3"},
		{Date: at(3), EventType: EventGrabbed, ID: 5, MovieID: 6, DownloadID: "download-1", SourceTitle: "release-8", GUID: "guid-2", Indexer: "indexer-1", InfoURL: "infourl-1"},
		{Date: at(4), EventType: EventFileDeleted, ID: 6, MovieID: 5, SourceTitle: "release-1"},
		{Date: at(4), EventType: EventDownloadImported, ID: 7, MovieID: 5, DownloadID: "download-3", SourceTitle: "release-3"},
		{Date: at(5), EventType: EventDownloadFailed, ID: 8, MovieID: 1, DownloadID: "download-4", SourceTitle: "release-5", Indexer: "indexer-2", Message: "message-1"},
	}
	c, s := start(t)
	s.On("GET /api/v3/history/since?date=2001-01-01T00:00:00Z", arrtest.File(t, recorded+"history-since.json"))
	s.On("GET /api/v3/history/movie?movieId=5", arrtest.File(t, recorded+"history-since.json"))
	got, err := c.HistorySince(t.Context(), at(0))
	if err != nil {
		t.Fatal(err)
	}
	same(t, "HistorySince", got, want)
	got, err = c.HistoryForMovie(t.Context(), 5, EventDownloadFailed, EventFileDeleted)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "HistoryForMovie of two events", got, []HistoryRecord{want[1], want[5], want[7]})
}

// The numbers are those of Radarr's MovieHistoryEventType, which skip 2 and 5.
func TestEvents(t *testing.T) {
	for e, want := range map[EventType]string{
		1: "grabbed", 3: "downloadFolderImported", 4: "downloadFailed", 6: "movieFileDeleted", 7: "movieFolderImported", 8: "movieFileRenamed", 9: "downloadIgnored",
		0: "EventType(0)", 2: "EventType(2)", 5: "EventType(5)", 10: "EventType(10)", -1: "EventType(-1)",
	} {
		if e.String() != want {
			t.Errorf("%d = %q, want %q", int(e), e, want)
		}
	}
	c, s := start(t)
	s.On("GET /api/v3/history/movie?movieId=1", arrtest.OK(`[{"id":1,"eventType":"new"},{"id":2,"eventType":5},{"id":3,"eventType":""},{"id":4,"eventType":"movieFileRenamed"}]`))
	got, err := c.HistoryForMovie(t.Context(), 1)
	if err != nil || len(got) != 4 || got[0].EventType != 0 || got[1].EventType != 0 || got[2].EventType != 0 || got[3].EventType != EventFileRenamed {
		t.Errorf("= %+v, %v", got, err)
	}
}

func TestRecordedTagsRootFoldersAndQueue(t *testing.T) {
	c, s := start(t)
	s.On("GET /api/v3/tag", arrtest.File(t, recorded+"tags.json"))
	s.On("GET /api/v3/rootfolder", arrtest.File(t, recorded+"rootfolders.json"))
	s.On("GET /api/v3/queue/details", arrtest.File(t, recorded+"queue.json"))
	tags, err := c.Tags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	same(t, "Tags", tags, []arrapi.Tag{{Label: "tag-1", ID: 1}, {Label: "tag-2", ID: 3}, {Label: "tag-3", ID: 2}})
	folders, err := c.RootFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	same(t, "RootFolders", folders, []string{"/movies/root-2", "/movies/root-1"})
	if queue, err := c.Queue(t.Context()); err != nil || len(queue) != 0 {
		t.Errorf("Queue = %v, %v; want none", queue, err)
	}
}

func TestQueue(t *testing.T) {
	c, s := start(t)
	s.On("GET /api/v3/queue/details", arrtest.OK(`[
		{"id":901,"title":"Example.Movie","downloadId":"SAB_1","downloadClient":"SABnzbd","trackedDownloadState":"importBlocked","status":"completed",
			"statusMessages":[{"title":"Example.Movie.mkv","messages":["Not an upgrade"]},{"title":"sample","messages":null}],"movieId":41,"size":1.5e9,"sizeleft":2.5e8},
		{"id":902,"title":"Held","trackedDownloadState":null,"movieId":42,"size":5,"sizeleft":5},
		{"id":903,"title":"Unknown","downloadId":"q","trackedDownloadState":7,"movieId":null}]`))
	got, err := c.Queue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	same(t, "Queue", got, []QueueItem{
		{
			Title: "Example.Movie", DownloadID: "SAB_1", DownloadClient: "SABnzbd", State: arrapi.DownloadImportBlocked, MovieID: 41, Size: 1.5e9, SizeLeft: 2.5e8,
			Messages: []arrapi.StatusMessage{{Title: "Example.Movie.mkv", Messages: []string{"Not an upgrade"}}, {Title: "sample"}},
		},
		{Title: "Held", MovieID: 42, Size: 5, SizeLeft: 5},
		{Title: "Unknown", DownloadID: "q"},
	})
	for _, state := range []string{"downloading", "importBlocked", "importPending", "importing", "imported", "failedPending", "failed", "ignored"} {
		s.On("GET /api/v3/queue/details", arrtest.OK(`[{"trackedDownloadState":"`+state+`"},{"trackedDownloadState":"`+state+`x"}]`))
		if got, err := c.Queue(t.Context()); err != nil || len(got) != 2 || string(got[0].State) != state || got[1].State != "" {
			t.Errorf("%s = %+v, %v", state, got, err)
		}
	}
}

// TestReleases reads an answer built from Radarr's ReleaseResource, since a recorded
// search would count at the indexers. A download link must appear nowhere.
func TestReleases(t *testing.T) {
	const search = "GET /api/v3/release?movieId=41"
	c, s := start(t)
	built := arrtest.File(t, "built/"+recorded+"releases.json")
	s.On(search, built, arrtest.Status(503))
	got, err := c.MovieReleases(t.Context(), 41)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if len(got[i].Rejections) == 0 {
			got[i].Rejections = nil
		}
	}
	same(t, "the releases", got, []Release{
		{
			GUID: "g-1", Indexer: "indexer-1", Title: "Example.Movie.2011.1080p.BluRay.x264-GRP", Quality: "Bluray-1080p", InfoHash: "hash-1", InfoURL: "info-1",
			Size: 1_001_000_000, IndexerID: 3, MappedMovieID: 41, Approved: true,
		},
		{
			GUID: "g-2", Indexer: "indexer-2", Title: "Example.Movie.2011.720p.HDTV.x264-OTHER", Quality: "HDTV-720p",
			Rejections: []string{"Quality not wanted in profile", "Not an upgrade for existing movie file"}, Size: 1_002_000_000, IndexerID: 4, MappedMovieID: 41, Rejected: true,
		},
		{
			GUID: "g-3", Indexer: "indexer-1", Title: "Unknown.Movie.2011.1080p.WEB-DL", Quality: "WEBDL-1080p", InfoHash: "hash-3",
			Rejections: []string{"Waiting for better quality release"}, IndexerID: 3, TemporarilyRejected: true,
		},
	})
	if b, err := json.Marshal(got); err != nil || !strings.Contains(built.Body, "LINKSECRET") || strings.Contains(string(b), "LINKSECRET") {
		t.Errorf("a download link in %s, %v", b, err)
	}
	if _, err := c.MovieReleases(t.Context(), 41); !isStatus(err, 503) {
		t.Errorf("err = %v, want the 503", err)
	}
	const asked = "GET /api/v3/system/status"
	wantSent(t, s, asked, search, asked, search) // once each: every search counts at the indexers
}

func TestPosterRescanAndGrab(t *testing.T) {
	c, s := start(t)
	s.On("GET /api/v3/mediacover/41/poster.jpg", arrtest.OK("\xff\xd8\xff"))
	s.On("POST /api/v3/command", arrtest.Answer{Status: 201, Body: `{"id":1}`})
	s.On("POST /api/v3/release", arrtest.OK(`{"guid":"g-1","indexerId":3}`), arrtest.Answer{Status: 404, Body: `{"message":"Unable to find matching movie, will need to be manually provided"}`})
	if got, found, err := c.Poster(t.Context(), 41); err != nil || !found || got.ContentType != "image/jpeg" {
		t.Errorf("Poster = %+v, %t, %v", got, found, err)
	}
	if err := c.RescanMovie(t.Context(), 41); err != nil {
		t.Error(err)
	}
	if err := c.Grab(t.Context(), "g-1", 3); err != nil {
		t.Error(err)
	}
	if e, ok := errors.AsType[*arrapi.GrabError](c.Grab(t.Context(), "g-1", 3)); !ok || e.Reason != arrapi.GrabUnmapped {
		t.Errorf("Grab = %v, want GrabUnmapped", e)
	}
	if got := s.Bodies()[0]; !strings.Contains(got, `"name":"RescanMovie"`) || !strings.Contains(got, `"movieId":41`) {
		t.Errorf("the rescan's body = %s", got)
	}
	wantSent(t, s, "GET /api/v3/mediacover/41/poster.jpg", "POST /api/v3/command",
		"GET /api/v3/system/status", "POST /api/v3/release", "GET /api/v3/system/status", "POST /api/v3/release")
}

// TestBadArgumentsAreNotSent: 0 is what an app has that does not know the id.
func TestBadArgumentsAreNotSent(t *testing.T) {
	s := arrtest.New(t)
	c := client(t, s.URL)
	ctx := t.Context()
	for name, err := range map[string]error{
		"MovieByID":       third(c.MovieByID(ctx, 0)),
		"HistoryForMovie": second(c.HistoryForMovie(ctx, 0)),
		"Poster":          third(c.Poster(ctx, 0)),
		"RescanMovie":     c.RescanMovie(ctx, 0),
		"MovieReleases":   second(c.MovieReleases(ctx, 0)),
		"Grab":            c.Grab(ctx, "g-1", 0),
	} {
		if !errors.Is(err, arrapi.ErrArgument) {
			t.Errorf("%s: %v, want ErrArgument", name, err)
		}
	}
	wantSent(t, s)
}

func third[T any](_ T, _ bool, err error) error { return err }

// A client for Radarr never reads a Sonarr, whose tags and folders look the same.
func TestSonarrIsNotRadarr(t *testing.T) {
	s := arrtest.New(t)
	s.On("GET /api/v3/system/status", arrtest.File(t, "sonarr/v4-api-v3/system-status.json"))
	_, err := client(t, s.URL).Tags(t.Context())
	if e, ok := errors.AsType[*rest.AnswerError](err); !ok || e.Field != "/appName" {
		t.Errorf("Tags = %v, want a *rest.AnswerError at /appName", err)
	}
	wantSent(t, s, "GET /api/v3/system/status")
}

func TestClient(t *testing.T) {
	c := client(t, "http://192.0.2.10:7878")
	if !c.Unencrypted() || strings.Contains(fmt.Sprintf("%v %+v %#v", c, c, *c), "test-key") {
		t.Error("want a Client that says its key goes in the clear, and does not print it")
	}
	if _, err := New("http://radarr", masked.Secret{}, httpclient.New(time.Second)); !errors.Is(err, arrapi.ErrKey) {
		t.Errorf("New = %v, want ErrKey", err)
	}
	for base, want := range map[string]string{"https://r.example/radarr/": "https://r.example/radarr/movie/603", "": ""} {
		if got := (&Movie{IDs: ExternalIDs{TMDB: 603}}).WebURL(base); got != want {
			t.Errorf("WebURL(%q) = %q, want %q", base, got, want)
		}
	}
	if got := (&Movie{}).WebURL("https://r.example"); got != "" {
		t.Errorf("WebURL without a number = %q", got)
	}
}
