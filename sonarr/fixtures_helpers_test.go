package sonarr

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/arrtest"
)

// The recorded series, by public TVDB id, and an id no server has.
const (
	tvdbCodeGeass  = 79525
	tvdbFirefly    = 78874
	absentSeriesID = 99999999
)

const (
	dirSonarrV4APIv3  = "sonarr/v4-api-v3"
	dirSonarrV5APIv5  = "sonarr/v5-api-v5"
	dirSonarrV5Refuse = "sonarr/v5-api-v3-refusal"
)

// sonarrShape is what differs between the two Sonarr recordings.
type sonarrShape struct{ label, dir, prefix, filesQuery string }

func sonarrV4APIv3Shape() sonarrShape {
	return sonarrShape{label: "Sonarr v4 (API v3)", dir: dirSonarrV4APIv3, prefix: sonarrV4Prefix, filesQuery: "&includeEpisodeFile=true"}
}

func sonarrV5APIv5Shape() sonarrShape {
	return sonarrShape{label: "Sonarr v5 (API v5)", dir: dirSonarrV5APIv5, prefix: sonarrV5Prefix, filesQuery: "&includeSubresources=episodeFile"}
}

// fixtureSince is the time the replay tests pass to HistorySince.
var fixtureSince = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// fixtureDir is the recording dir of arrtest.
func fixtureDir(dir string) string {
	return filepath.Join("..", "arrtest", "recorded", filepath.FromSlash(dir))
}

// replay returns a client of the recorded server of sh and that server, whose series
// list is seriesFile.
func replay(t *testing.T, sh sonarrShape, seriesFile string) (*Client, *arrtest.Server) {
	t.Helper()
	srv := arrtest.New(t, arrtest.App(sh.dir))
	b := srv.Body(seriesFile)
	srv.Handle(sh.prefix+"/series", func(w http.ResponseWriter, _ *http.Request) { srv.Write(w, http.StatusOK, b) })
	c, err := New(srv.URL(), testKey, WithBaseDelay(time.Millisecond), WithLogger(slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	return c, srv
}

// asked is what srv was asked, as "METHOD target".
func asked(srv *arrtest.Server) []string {
	var out []string
	for _, r := range srv.Requests() {
		out = append(out, r.Method+" "+r.Target)
	}
	return out
}

// The values both Sonarr recordings carry: Code Geass's files and episodes, the tag
// list and the history sample. Each engine's tests assert them field by field, beside
// the values only that engine maps.

func codeGeassAlternateTitles() []string {
	return []string{
		"Code Geass: Lelouch of the Rebellion R2", "Code Geass: Lelouch of the Rebellion",
		"コードギアス 反逆のルルーシュ", "コードギアス 反逆のルルーシュ R2",
		"Code Geass", "Code Geass R2", "Code Geass S1", "Code Geass S2",
	}
}

// codeGeassFiles are three of the series' 51 recorded files: the first, the first of
// season 2 and the one special with a file.
func codeGeassFiles() map[int]EpisodeFile {
	file := func(id, season int, rel string, size int64, group, codec string, audio ...string) EpisodeFile {
		return EpisodeFile{
			MediaInfo:    &arrapi.MediaInfo{VideoCodec: codec, AudioLanguages: audio},
			Revision:     &arrapi.Revision{Version: 1},
			RelativePath: rel,
			Path:         "/tv/folder-1/" + rel,
			ReleaseGroup: group,
			ID:           id,
			Season:       season,
			Size:         size,
		}
	}
	return map[int]EpisodeFile{
		1:  file(1, 1, "Season 01/episode-file-1.mkv", 1023000000, "group-3", "x265", "jpn", "jpn", "eng"),
		26: file(26, 2, "Season 02/episode-file-26.mkv", 1042000000, "group-4", "x264", "eng", "jpn", "jpn", "jpn"),
		51: file(51, 0, "Season 00/episode-file-51.mkv", 1000000000, "group-1", "x264", "jpn"),
	}
}

// codeGeassEpisodes are five of the series' 102 recorded episodes with the given
// episode TVDB ids (0 for every one in the recorded Sonarr v5 (API v5) answer, a series
// not refreshed since its metadata carried the ids): S01E01, S02E01, a special
// with an absolute number, the one special with a file and the last special.
func codeGeassEpisodes(tvdb map[int]int) map[int]Episode {
	ep := func(id, season, number, absolute, fileID int, title, airDate string) Episode {
		return Episode{
			Title: title, AirDate: airDate, ID: id, SeriesID: 1, Season: season, Number: number,
			Absolute: absolute, TVDBID: tvdb[id], FileID: fileID, HasFile: fileID != 0,
		}
	}
	return map[int]Episode{
		1:   ep(1, 1, 1, 1, 1, "The Day a New Demon Was Born", "2006-10-05"),
		26:  ep(26, 2, 1, 27, 26, "The Day a Demon Awakens", "2008-04-06"),
		54:  ep(54, 0, 4, 52, 0, "Code Geass: Lelouch of the Re;surrection", "2019-02-09"),
		63:  ep(63, 0, 13, 0, 51, "Code Geass: Oz the Reflection Picture Drama", "2013-01-10"),
		102: ep(102, 0, 53, 0, 0, "Picture Drama: Re;f 103.00 - Fragment of the Deep Sea", "2019-12-05"),
	}
}

func recordedTags() []arrapi.Tag {
	return []arrapi.Tag{{Label: "tag-1", ID: 1}, {Label: "tag-2", ID: 4}, {Label: "tag-3", ID: 2}, {Label: "tag-4", ID: 3}}
}

// recordedHistory is the recorded history sample, oldest first; its last record
// differs between the two recordings.
func recordedHistory(last HistoryRecord) []HistoryRecord {
	at := func(h int) time.Time { return fixtureSince.Add(time.Duration(h) * time.Hour) }
	return []HistoryRecord{
		{
			Date: at(0), EventType: EventGrabbed, ID: 1, SeriesID: 3, EpisodeID: 104, DownloadID: "download-1", SourceTitle: "release-7",
			GUID: "guid-1", Indexer: "indexer-1", InfoURL: "infourl-1", Source: arrapi.SourceRSS,
		},
		{Date: at(1), EventType: EventDownloadImported, ID: 2, SeriesID: 3, EpisodeID: 104, DownloadID: "download-1", SourceTitle: "release-6"},
		{
			Date: at(2), EventType: EventGrabbed, ID: 3, SeriesID: 3, EpisodeID: 104, DownloadID: "download-2", SourceTitle: "release-5",
			GUID: "guid-2", Indexer: "indexer-3", InfoURL: "infourl-2", Source: arrapi.SourceRSS,
		},
		{Date: at(3), EventType: EventFileDeleted, ID: 4, SeriesID: 3, EpisodeID: 104, SourceTitle: "release-2"},
		{Date: at(3), EventType: EventDownloadImported, ID: 5, SeriesID: 3, EpisodeID: 104, DownloadID: "download-2", SourceTitle: "release-5"},
		{
			Date: at(4), EventType: EventGrabbed, ID: 6, SeriesID: 4, EpisodeID: 103, DownloadID: "download-3", SourceTitle: "release-3",
			GUID: "guid-3", Indexer: "indexer-2", InfoURL: "infourl-3", Source: arrapi.SourceRSS,
		},
		{Date: at(5), EventType: EventDownloadImported, ID: 7, SeriesID: 4, EpisodeID: 103, DownloadID: "download-3", SourceTitle: "release-4"},
		last,
	}
}

func withoutDate(r HistoryRecord) HistoryRecord {
	r.Date = time.Time{}
	return r
}

// wantGrabFields holds over whatever a recording's window held, so a renamed data key
// fails on the next re-record even where the wants are rewritten from it.
func wantGrabFields(t *testing.T, got []HistoryRecord) {
	t.Helper()
	for _, r := range got {
		switch {
		case r.EventType == EventGrabbed && (r.GUID == "" || r.Indexer == "" || r.DownloadID == "" || r.Source == ""):
			t.Errorf("grabbed record %d lacks a grab field: %+v", r.ID, r)
		case r.EventType == EventDownloadFailed && r.Message == "":
			t.Errorf("downloadFailed record %d has no Message", r.ID)
		}
	}
}

// checkCodeGeassEpisodes asserts the recorded episode list: 102 episodes of series 1,
// want's episodes field by field, a file id exactly where HasFile, and, when files is
// set, every episode's File equal to the EpisodeFiles answer's file of its FileID
// (nil without one); files nil means Episode.File must be nil throughout.
func checkCodeGeassEpisodes(t *testing.T, got []Episode, want map[int]Episode, files map[int]EpisodeFile) {
	t.Helper()
	if len(got) != 102 {
		t.Fatalf("len(episodes) = %d, want 102", len(got))
	}
	byID := map[int]Episode{}
	withFile := 0
	for _, e := range got {
		byID[e.ID] = e
		if e.SeriesID != 1 || e.HasFile != (e.FileID != 0) {
			t.Errorf("episode %d: SeriesID %d, HasFile %t, FileID %d", e.ID, e.SeriesID, e.HasFile, e.FileID)
		}
		if e.HasFile {
			withFile++
		}
		switch {
		case files == nil && e.File != nil:
			t.Errorf("episode %d: File = %+v, want nil", e.ID, *e.File)
		case files != nil && e.HasFile && (e.File == nil || !reflect.DeepEqual(*e.File, files[e.FileID])):
			t.Errorf("episode %d: File = %s, want the EpisodeFiles answer's file %d", e.ID, show(e.File), e.FileID)
		case files != nil && !e.HasFile && e.File != nil:
			t.Errorf("episode %d has no file but File = %+v", e.ID, *e.File)
		}
	}
	if withFile != 51 {
		t.Errorf("%d episodes have a file, want 51", withFile)
	}
	for id, w := range want {
		g, ok := byID[id]
		if !ok {
			t.Errorf("no episode %d", id)
			continue
		}
		g.File = nil
		assertFields(t, g, w)
	}
}

// codeGeassFileList asserts the recorded file list (51 files, want's files field by
// field, every one with a revision and media info, no "" or "und" language) and
// returns it by id.
func codeGeassFileList(t *testing.T, got []EpisodeFile) map[int]EpisodeFile {
	t.Helper()
	if len(got) != 51 {
		t.Fatalf("len(files) = %d, want 51", len(got))
	}
	byID := map[int]EpisodeFile{}
	for _, f := range got {
		byID[f.ID] = f
		if f.Revision == nil || f.MediaInfo == nil || slices.Contains(f.MediaInfo.AudioLanguages, "") || slices.Contains(f.MediaInfo.AudioLanguages, "und") {
			t.Errorf("file %d: Revision %s, MediaInfo %s", f.ID, show(f.Revision), show(f.MediaInfo))
		}
	}
	if len(byID) != 51 {
		t.Errorf("%d distinct file ids, want 51", len(byID))
	}
	for id, w := range codeGeassFiles() {
		assertFields(t, byID[id], w)
	}
	return byID
}

// recordedReads runs, as subtests on c, every read whose recorded answer both Sonarr
// recordings share in shape: Code Geass's episodes with and without files, its files,
// the history sample, tags, root folders and a media cover URL under sh's prefix.
func recordedReads(t *testing.T, c *Client, sh sonarrShape, tvdb map[int]int, lastHistory HistoryRecord) {
	t.Run("EpisodeFiles", func(t *testing.T) {
		got, err := c.EpisodeFiles(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		codeGeassFileList(t, got)
	})
	t.Run("Episodes", func(t *testing.T) {
		got, err := c.Episodes(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		checkCodeGeassEpisodes(t, got, codeGeassEpisodes(tvdb), nil)
	})
	t.Run("EpisodesWithFiles", func(t *testing.T) {
		files, err := c.EpisodeFiles(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.EpisodesWithFiles(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		checkCodeGeassEpisodes(t, got, codeGeassEpisodes(tvdb), codeGeassFileList(t, files))
	})
	t.Run("HistorySince", func(t *testing.T) {
		got, err := c.HistorySince(t.Context(), fixtureSince)
		if err != nil {
			t.Fatal(err)
		}
		want := recordedHistory(lastHistory)
		if len(got) != len(want) {
			t.Fatalf("history = %+v, want %+v", got, want)
		}
		for i, w := range want {
			if g := got[i]; !g.Date.Equal(w.Date) || withoutDate(g) != withoutDate(w) {
				t.Errorf("history[%d] = %+v, want %+v", i, g, w)
			}
		}
		wantGrabFields(t, got)
		grabbed, err := c.HistorySince(t.Context(), fixtureSince, EventGrabbed)
		if err != nil {
			t.Fatal(err)
		}
		var ids, wantIDs []int
		for _, r := range grabbed {
			ids = append(ids, r.ID)
		}
		for _, r := range want {
			if r.EventType == EventGrabbed {
				wantIDs = append(wantIDs, r.ID)
			}
		}
		if !slices.Equal(ids, wantIDs) {
			t.Errorf("grabbed records = %v, want %v", ids, wantIDs)
		}
	})
	t.Run("Tags", func(t *testing.T) {
		got, err := c.Tags(t.Context())
		if err != nil || !slices.Equal(got, recordedTags()) {
			t.Errorf("Tags = %+v, %v; want %+v", got, err, recordedTags())
		}
	})
	t.Run("RootFolders", func(t *testing.T) {
		got, err := c.RootFolders(t.Context())
		if want := []string{"/tv/root-2", "/tv/root-1"}; err != nil || !slices.Equal(got, want) {
			t.Errorf("RootFolders = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("Commands", func(t *testing.T) {
		got, err := c.Commands(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := recordedCommands(t, sh.dir)
		if len(got) != len(want) {
			t.Fatalf("Commands returned %d commands, want the %d recorded", len(got), len(want))
		}
		for i, w := range want {
			if g := got[i]; g.ID != w.id || g.Name != w.name || !knownCommandStatus(g.Status) {
				t.Errorf("command %d = %+v, want id %d, name %q and a known status", i, g, w.id, w.name)
			}
		}
	})
	t.Run("Queue", func(t *testing.T) {
		got, err := c.Queue(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		checkReplayedQueue(t, got, recordedDownloadIDs(t, fixtureDir(sh.dir)))
	})
	t.Run("MediaCoverURL", func(t *testing.T) {
		got, err := c.MediaCoverURL(t.Context(), 1, "poster.jpg")
		if want := c.t.BaseURL() + sh.prefix + "/mediacover/1/poster.jpg"; err != nil || got != want {
			t.Errorf("MediaCoverURL = %q, %v; want %q", got, err, want)
		}
	})
}

// recordedCommand is one item of a recorded commands.json, read without the engine.
type recordedCommand struct {
	name string
	id   int
}

func recordedCommands(t *testing.T, dir string) []recordedCommand {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir(dir), "commands.json"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	var items []struct {
		Name string `json:"name"`
		ID   int    `json:"id"`
	}
	if err := json.Unmarshal(b, &items); err != nil || len(items) == 0 {
		t.Fatalf("commands.json lists no command: %v", err)
	}
	out := make([]recordedCommand, 0, len(items))
	for _, it := range items {
		if it.ID == 0 || it.Name == "" {
			t.Fatal("commands.json holds a command without an id and a name")
		}
		out = append(out, recordedCommand{name: it.Name, id: it.ID})
	}
	return out
}

func knownCommandStatus(s arrapi.CommandStatus) bool {
	return slices.Contains([]arrapi.CommandStatus{
		arrapi.CommandQueued, arrapi.CommandStarted, arrapi.CommandCompleted, arrapi.CommandFailed,
		arrapi.CommandAborted, arrapi.CommandCancelled, arrapi.CommandOrphaned,
	}, s)
}

// hideAPI answers /api with a 404 that has no version, as a reverse proxy does.
func hideAPI(srv *arrtest.Server) {
	srv.Handle("/api", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
}

// recordedDownloadIDs is the sorted set of non-empty downloadIds in dir's recorded
// queue.json, read without the engine.
func recordedDownloadIDs(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "queue.json"))
	if err != nil {
		t.Fatalf("%v", err)
	}
	var items []struct {
		DownloadID string `json:"downloadId"`
	}
	if err := json.Unmarshal(b, &items); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.DownloadID != "" {
			out = append(out, it.DownloadID)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// checkReplayedQueue checks a queue read over a recording: every recorded download is
// listed, and each item's state is "" or a known one and its sizes are not negative.
func checkReplayedQueue(t *testing.T, got []QueueItem, wantIDs []string) {
	t.Helper()
	var ids []string
	for i, q := range got {
		if q.State != "" && !slices.Contains(knownDownloadStates, q.State) || q.Size < 0 || q.SizeLeft < 0 {
			t.Errorf("queue item %d = %+v, want a known state and sizes of 0 or more", i, q)
		}
		if q.DownloadID != "" {
			ids = append(ids, q.DownloadID)
		}
	}
	slices.Sort(ids)
	if ids = slices.Compact(ids); !slices.Equal(ids, wantIDs) {
		t.Errorf("queue download ids = %q, want the recorded %q", ids, wantIDs)
	}
}

var knownDownloadStates = []arrapi.DownloadState{
	arrapi.DownloadDownloading, arrapi.DownloadImportBlocked, arrapi.DownloadImportPending, arrapi.DownloadImporting,
	arrapi.DownloadImported, arrapi.DownloadFailedPending, arrapi.DownloadFailed, arrapi.DownloadIgnored,
}
