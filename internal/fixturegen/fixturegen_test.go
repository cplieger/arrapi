package fixturegen_test

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/detect"
	"github.com/cplieger/arrapi/v4/internal/fixturegen"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/masked"
)

type language struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

type stats struct {
	EpisodeFileCount int `json:"episodeFileCount"`
}

type series struct {
	Language   *language `json:"language"`
	Title      string    `json:"title"`
	Overview   string    `json:"overview"`
	SeriesType string    `json:"seriesType"`
	Seasons    []season  `json:"seasons"`
	Tags       []int     `json:"tags"`
	Statistics stats     `json:"statistics"`
	ID         int       `json:"id"`
	TVDBID     int       `json:"tvdbId"`
}

type season struct {
	SeasonNumber int  `json:"seasonNumber"`
	Monitored    bool `json:"monitored"`
}

type episode struct {
	File          *file  `json:"episodeFile"`
	ID            int    `json:"id"`
	SeriesID      int    `json:"seriesId"`
	EpisodeFileID int    `json:"episodeFileId"`
	AirDate       string `json:"airDate"`
}

type file struct {
	RelativePath string `json:"relativePath"`
	Path         string `json:"path"`
	SceneName    string `json:"sceneName"`
	ReleaseGroup string `json:"releaseGroup"`
	ID           int    `json:"id"`
	SeasonNumber int    `json:"seasonNumber"`
	Size         int64  `json:"size"`
}

type history struct {
	Date      time.Time       `json:"date"`
	EventType json.RawMessage `json:"eventType"`
	ID        int             `json:"id"`
	SeriesID  int             `json:"seriesId"`
}

type tag struct {
	Label string `json:"label"`
	ID    int    `json:"id"`
}

type root struct {
	Path string `json:"path"`
}

type apiDoc struct {
	Current    json.RawMessage   `json:"current"`
	Deprecated []json.RawMessage `json:"deprecated"`
}

var rules = fixturegen.Rules{
	reflect.TypeFor[series]():  {"id": {Kind: fixturegen.ID, Role: "series"}, "tags": {Kind: fixturegen.ID, Role: "tag"}},
	reflect.TypeFor[stats]():   {"episodeFileCount": {Kind: fixturegen.FileCount, Role: "series"}},
	reflect.TypeFor[episode](): {"id": {Kind: fixturegen.ID, Role: "episode"}, "seriesId": {Kind: fixturegen.ID, Role: "series"}, "episodeFileId": {Kind: fixturegen.ID, Role: "episodefile"}},
	reflect.TypeFor[file](): {
		"id":           {Kind: fixturegen.ID, Role: "episodefile"},
		"size":         {Kind: fixturegen.Size},
		"relativePath": {Kind: fixturegen.RelPath, Role: "episode-file"},
		"path":         {Kind: fixturegen.Path, Role: "episode-file", Root: "/tv"},
		"sceneName":    {Kind: fixturegen.Pseudo, Role: "scene"},
		"releaseGroup": {Kind: fixturegen.Pseudo, Role: "group"},
	},
	reflect.TypeFor[history](): {"id": {Kind: fixturegen.ID, Role: "history"}, "seriesId": {Kind: fixturegen.ID, Role: "series"}, "date": {Kind: fixturegen.Date}},
	reflect.TypeFor[tag]():     {"id": {Kind: fixturegen.ID, Role: "tag"}, "label": {Kind: fixturegen.Pseudo, Role: "tag"}},
	reflect.TypeFor[root]():    {"path": {Kind: fixturegen.RootPath, Root: "/tv"}},
}

func decode(t *testing.T, s string) any {
	t.Helper()
	v, err := fixturegen.Decode([]byte(s))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return v
}

func render(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProjectKeepsOnlyDeclaredMembers(t *testing.T) {
	in := decode(t, `{
		"title": "T", "overview": "o", "appData": "/config", "tvdbId": 5,
		"language": {"name": "English", "id": 1, "extra": true},
		"seasons": [{"seasonNumber": 1, "statistics": {"x": 1}}, null],
		"tags": [1, 2],
		"statistics": {"episodeFileCount": 2, "sizeOnDisk": 9},
		"images": [{"remoteUrl": "https://example.invalid/x.jpg"}]
	}`)
	got := render(t, project(t, in, reflect.TypeFor[series]()))
	want := `{"arrapiUnknownField":1,"language":{"arrapiUnknownField":1,"id":1,"name":"English"},` +
		`"overview":"o","seasons":[{"arrapiUnknownField":1,"seasonNumber":1},null],` +
		`"statistics":{"arrapiUnknownField":1,"episodeFileCount":2},"tags":[1,2],"title":"T","tvdbId":5}`
	if got != want {
		t.Fatalf("projected\n got %s\nwant %s", got, want)
	}
}

func project(t *testing.T, v any, typ reflect.Type) any {
	t.Helper()
	p, err := fixturegen.Project(v, typ)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	return p
}

func TestProjectNamesTheMemberItRefuses(t *testing.T) {
	for in, want := range map[string]string{
		`{"seasons": [{"seasonNumber": 1}, {"seasonNumber": "/config/x"}]}`: "fixturegen: member seasons[1].seasonNumber: a JSON string that int does not decode",
		`"/config/x"`: "fixturegen: member (the answer): a JSON string that fixturegen_test.series does not decode",
	} {
		_, err := fixturegen.Project(decode(t, in), reflect.TypeFor[series]())
		if err == nil || err.Error() != want {
			t.Errorf("Project(%s) error = %v, want %q", in, err, want)
		}
	}
}

func TestProjectKeepsTheScalarsOfMembersThatDecodeThemselves(t *testing.T) {
	h := decode(t, `[{"date": "2026-01-02T03:04:05Z", "eventType": "grabbed", "data": {"downloadUrl": "x"}}]`)
	if got, want := render(t, project(t, h, reflect.TypeFor[[]history]())), `[{"arrapiUnknownField":1,"date":"2026-01-02T03:04:05Z","eventType":"grabbed"}]`; got != want {
		t.Fatalf("history\n got %s\nwant %s", got, want)
	}
	a := decode(t, `{"current": "v5", "deprecated": ["v3"], "build": "x"}`)
	if got, want := render(t, project(t, a, reflect.TypeFor[apiDoc]())), `{"arrapiUnknownField":1,"current":"v5","deprecated":["v3"]}`; got != want {
		t.Fatalf("api\n got %s\nwant %s", got, want)
	}
	nested := decode(t, `{"current": "v5", "deprecated": ["v3", {"x": 1}]}`)
	if _, err := fixturegen.Project(nested, reflect.TypeFor[apiDoc]()); err == nil || !strings.Contains(err.Error(), "member deprecated[1]: a JSON object") {
		t.Fatalf("Project kept an object under a member that decodes itself: %v", err)
	}
}

// planted values no real answer carries: a timestamp, a size and an internal id.
const (
	plantedDate = "2031-07-09T13:57:11Z"
	plantedSize = "7777777777"
	plantedID   = "987654"
)

func plantedRecording(t *testing.T) *fixturegen.Recording {
	t.Helper()
	r := fixturegen.NewRecording(rules)
	for _, dir := range []string{"a", "b"} {
		r.AddJSON(dir+"/series.json", decode(t, `[{"id": 987654, "title": "Code Geass", "tvdbId": 79525, "tags": [987654, 3],
			"statistics": {"episodeFileCount": 51}},
			{"id": 40, "title": "Firefly", "tags": [], "statistics": {"episodeFileCount": 14}},
			{"id": 41, "title": "Empty", "statistics": {"episodeFileCount": 0}}]`), reflect.TypeFor[[]series]())
		r.AddJSON(dir+"/episodes.json", decode(t, `[
			{"id": 987654, "seriesId": 987654, "episodeFileId": 987654, "airDate": "2006-10-06"},
			{"id": 12, "seriesId": 987654, "episodeFileId": 987654, "airDate": "2006-10-13"},
			{"id": 13, "seriesId": 987654, "episodeFileId": 0},
			{"id": 14, "seriesId": 987654, "episodeFileId": 500, "episodeFile": {"id": 500, "size": 1234567, "seasonNumber": 1,
				"relativePath": "Season 01/Code Geass - S01E03.mkv", "path": "/media/tv/Code Geass/Season 01/Code Geass - S01E03.mkv"}}]`),
			reflect.TypeFor[[]episode]())
		r.AddJSON(dir+"/files.json", decode(t, `[
			{"id": 987654, "size": 7777777777, "seasonNumber": 1, "relativePath": "Season 01/Code Geass - S01E01-E02.mkv",
			 "path": "/media/tv/Code Geass/Season 01/Code Geass - S01E01-E02.mkv", "sceneName": "Code.Geass.S01E01.1080p-SHADOWGRP", "releaseGroup": "SHADOWGRP"},
			{"id": 500, "size": 1234567, "seasonNumber": 1, "relativePath": "Season 01/Code Geass - S01E03.mkv",
			 "path": "/media/tv/Code Geass/Season 01/Code Geass - S01E03.mkv", "sceneName": "", "releaseGroup": "OTHERGRP"}]`),
			reflect.TypeFor[[]file]())
		r.AddJSON(dir+"/history.json", decode(t, `[
			{"id": 3, "seriesId": 40, "date": "2026-10-01T10:00:00Z", "eventType": "grabbed"},
			{"id": 987654, "seriesId": 987654, "date": "2031-07-09T13:57:11Z", "eventType": "downloadFolderImported"}]`),
			reflect.TypeFor[[]history]())
		r.AddJSON(dir+"/tags.json", decode(t, `[{"id": 3, "label": "private-label"}, {"id": 987654, "label": "kids"}]`), reflect.TypeFor[[]tag]())
		r.AddJSON(dir+"/rootfolders.json", decode(t, `[{"path": "/media/tv/"}]`), reflect.TypeFor[[]root]())
		r.Carries(dir, 987654, 2)
	}
	return r
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func written(t *testing.T, r *fixturegen.Recording) map[string]string {
	t.Helper()
	root := t.TempDir()
	n, err := r.Write(root)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	files := readTree(t, root)
	if n != len(files) {
		t.Fatalf("Write reported %d files, wrote %d", n, len(files))
	}
	return files
}

func list(t *testing.T, s string) []map[string]any {
	t.Helper()
	var v []map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWriteSynthesizesDeploymentNumbersAndTimes(t *testing.T) {
	r := plantedRecording(t)
	files := written(t, r)
	wantCounts := map[string]int{
		"id:series": 3, "id:tag": 2, "id:episode": 4, "id:episodefile": 2, "id:history": 2,
		"size": 2, "date": 2, "pseudo:scene": 1, "pseudo:group": 2, "pseudo:tag": 2, "pseudo:folder": 1, "pseudo:root": 1,
	}
	if got := r.Counts(); !maps.Equal(got, wantCounts) {
		t.Errorf("Counts = %v, want %v", got, wantCounts)
	}
	for name, body := range files {
		for _, p := range []string{plantedDate, plantedSize, plantedID, "1234567", "2026-10-01"} {
			if strings.Contains(body, p) {
				t.Errorf("%s still holds %s", name, p)
			}
		}
	}
	if files["a/series.json"] != files["b/series.json"] || files["a/files.json"] != files["b/files.json"] {
		t.Fatal("equal answers in two directories are not equal after synthesis")
	}
	ser := list(t, files["a/series.json"])
	eps := list(t, files["a/episodes.json"])
	fs := list(t, files["a/files.json"])
	hist := list(t, files["a/history.json"])
	tags := list(t, files["a/tags.json"])

	// Ascending real ids map to 1, 2, 3, ...: series 40 < 41 < 987654.
	if got := []any{ser[0]["id"], ser[1]["id"], ser[2]["id"]}; render(t, got) != `[3,1,2]` {
		t.Fatalf("series ids = %s, want [3,1,2]", render(t, got))
	}
	if render(t, ser[0]["tags"]) != `[2,1]` || render(t, tags) != `[{"arrapiUnknownField":1,"id":1,"label":"tag-2"},{"arrapiUnknownField":1,"id":2,"label":"tag-1"}]` {
		t.Fatalf("tag foreign keys or labels: series tags %s, tags %s", render(t, ser[0]["tags"]), render(t, tags))
	}
	// The multi-episode file's shared episodeFileId stays shared and joins its file.
	if eps[0]["episodeFileId"] != eps[1]["episodeFileId"] || render(t, eps[0]["episodeFileId"]) != render(t, fs[0]["id"]) {
		t.Fatalf("shared episodeFileId lost: %v %v, file %v", eps[0]["episodeFileId"], eps[1]["episodeFileId"], fs[0]["id"])
	}
	if render(t, eps[2]["episodeFileId"]) != "0" || render(t, eps[0]["seriesId"]) != render(t, ser[0]["id"]) {
		t.Fatal("a zero foreign key or a series foreign key changed meaning")
	}
	if render(t, eps[3]["episodeFile"].(map[string]any)["size"]) != render(t, fs[1]["size"]) {
		t.Fatal("an embedded file's size differs from its file list entry")
	}
	if render(t, fs[0]["size"]) != "1001000000" || render(t, fs[1]["size"]) != "1000000000" {
		t.Fatalf("sizes = %v %v, want ascending synthetic sizes", fs[0]["size"], fs[1]["size"])
	}
	if hist[0]["date"] != "2001-01-01T00:00:00Z" || hist[1]["date"] != "2001-01-01T01:00:00Z" {
		t.Fatalf("history dates = %v %v", hist[0]["date"], hist[1]["date"])
	}
	if render(t, hist[1]["seriesId"]) != render(t, ser[0]["id"]) || render(t, hist[1]["id"]) != "2" {
		t.Fatal("history foreign keys or ids not mapped")
	}
	counts := []string{
		render(t, ser[0]["statistics"].(map[string]any)["episodeFileCount"]),
		render(t, ser[1]["statistics"].(map[string]any)["episodeFileCount"]),
		render(t, ser[2]["statistics"].(map[string]any)["episodeFileCount"]),
	}
	if !slices.Equal(counts, []string{"2", "1", "0"}) {
		t.Fatalf("episodeFileCount = %v, want the carried 2, 1 without a file list, 0 kept", counts)
	}
	if eps[0]["airDate"] != "2006-10-06" {
		t.Fatal("airDate is public metadata and must be kept")
	}
}

func TestWritePseudonymizesDeploymentStrings(t *testing.T) {
	files := written(t, plantedRecording(t))
	for name, body := range files {
		for _, p := range []string{"/media", "SHADOWGRP", "OTHERGRP", "private-label", "kids", "Code Geass - S01E"} {
			if strings.Contains(body, p) {
				t.Errorf("%s still holds %q", name, p)
			}
		}
	}
	fs := list(t, files["a/files.json"])
	if fs[0]["relativePath"] != "Season 01/episode-file-2.mkv" || fs[0]["path"] != "/tv/folder-1/Season 01/episode-file-2.mkv" {
		t.Fatalf("paths = %v, %v", fs[0]["relativePath"], fs[0]["path"])
	}
	if fs[0]["sceneName"] != "scene-1" || fs[1]["sceneName"] != "" || fs[0]["releaseGroup"] != "group-2" {
		t.Fatalf("scene and group = %v %v %v", fs[0]["sceneName"], fs[1]["sceneName"], fs[0]["releaseGroup"])
	}
	roots := list(t, files["a/rootfolders.json"])
	if roots[0]["path"] != "/tv/root-1" {
		t.Fatalf("root folder = %v", roots[0]["path"])
	}
	ser := list(t, files["a/series.json"])
	if ser[0]["title"] != "Code Geass" {
		t.Fatal("an allowlisted title was replaced")
	}
}

func TestWritePseudonymizesStringsOffTheAllowlist(t *testing.T) {
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/series.json", decode(t, `{"title": "Kept", "overview": "my server notes"}`), reflect.TypeFor[series]())
	files := written(t, r)
	if got := files["a/series.json"]; !strings.Contains(got, `"overview": "text-1"`) || !strings.Contains(got, `"Kept"`) {
		t.Fatalf("series = %s", got)
	}
}

// A closed server enum names no deployment, so it is kept as recorded.
func TestWriteKeepsClosedServerEnums(t *testing.T) {
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/series.json", decode(t, `{"title": "Kept", "seriesType": "anime"}`), reflect.TypeFor[series]())
	if got := written(t, r)["a/series.json"]; !strings.Contains(got, `"seriesType": "anime"`) {
		t.Fatalf("series = %s", got)
	}
}

func TestWriteKeepsTheReleaseSource(t *testing.T) {
	type grab struct {
		ReleaseSource string `json:"releaseSource"`
	}
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/grab.json", decode(t, `{"releaseSource": "InteractiveSearch"}`), reflect.TypeFor[grab]())
	if got := written(t, r)["a/grab.json"]; !strings.Contains(got, `"releaseSource": "InteractiveSearch"`) {
		t.Fatalf("grab = %s", got)
	}
}

func TestWriteKeepsTheCommandStatus(t *testing.T) {
	type command struct {
		Status  string `json:"status"`
		Started string `json:"started"`
	}
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/commands.json", decode(t, `[{"status": "started"}, {"status": "completed"}]`), reflect.TypeFor[[]command]())
	got := written(t, r)["a/commands.json"]
	if !strings.Contains(got, `"status": "started"`) || !strings.Contains(got, `"status": "completed"`) {
		t.Fatalf("commands = %s", got)
	}
}

func TestWriteKeepsTheDownloadState(t *testing.T) {
	type item struct {
		State string `json:"trackedDownloadState"`
	}
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/queue.json", decode(t, `[{"trackedDownloadState": "importBlocked"}, {"trackedDownloadState": "downloading"}]`), reflect.TypeFor[[]item]())
	got := written(t, r)["a/queue.json"]
	if !strings.Contains(got, `"trackedDownloadState": "importBlocked"`) || !strings.Contains(got, `"trackedDownloadState": "downloading"`) {
		t.Fatalf("queue = %s", got)
	}
}

// An error answer's message and title are server-provided free text, so whatever they
// hold is replaced, whatever rules the recorder passes.
func TestWriteReplacesErrorText(t *testing.T) {
	for name, text := range map[string]string{
		"arbitrary text":        "Alice Example stores shows on volume wintermute",
		"a UNC path":            `Could not read \\nas\share\private`,
		"a symbol-led path":     "Could not read /🔥Media/private.mkv",
		"a public-looking word": "Not Found",
	} {
		t.Run(name, func(t *testing.T) {
			r := fixturegen.NewRecording(rules)
			doc := map[string]any{"message": text, "title": text + " (title)"}
			r.AddJSON("a/error.json", doc, reflect.TypeFor[transport.ErrorDoc]())
			r.AddJSON("a/series.json", decode(t, `{"title":"Code Geass"}`), reflect.TypeFor[series]())
			files := written(t, r)
			for f, body := range files {
				if strings.Contains(body, text) {
					t.Errorf("%s holds the error text", f)
				}
			}
			var got transport.ErrorDoc
			if err := json.Unmarshal([]byte(files["a/error.json"]), &got); err != nil {
				t.Fatal(err)
			}
			if string(got.Message) != `"error-1"` || string(got.Title) != `"error-2"` {
				t.Errorf("error doc = %s, %s; want error-1, error-2", got.Message, got.Title)
			}
			if !strings.Contains(files["a/series.json"], `"Code Geass"`) {
				t.Error("a series title was replaced with the error text")
			}
		})
	}
}

func TestWriteErrorRulesOverrideTheRecorders(t *testing.T) {
	own := maps.Clone(rules)
	own[reflect.TypeFor[transport.ErrorDoc]()] = map[string]fixturegen.Rule{"message": {Kind: fixturegen.Pseudo, Role: "kept"}}
	r := fixturegen.NewRecording(own)
	r.AddJSON("a/error.json", decode(t, `{"message":"Not Found"}`), reflect.TypeFor[transport.ErrorDoc]())
	if got := written(t, r)["a/error.json"]; !strings.Contains(got, `"message": "error-1"`) {
		t.Fatalf("error doc = %s", got)
	}
}

// A member named message on a DTO other than an error answer is not public metadata.
func TestWritePseudonymizesAMessageMember(t *testing.T) {
	type note struct {
		Message string `json:"message"`
	}
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/note.json", decode(t, `{"message":"my server notes"}`), reflect.TypeFor[note]())
	if got := written(t, r)["a/note.json"]; !strings.Contains(got, `"message": "text-1"`) {
		t.Fatalf("note = %s", got)
	}
}

// A status answer's instanceName is left out, the default (appName's own value) and
// a renamed one alike.
func TestWriteOmitsTheInstanceName(t *testing.T) {
	for _, name := range []string{"Sonarr", "Living Room Sonarr"} {
		t.Run(name, func(t *testing.T) {
			r := fixturegen.NewRecording(rules)
			r.AddJSON("a/system-status.json", decode(t, `{"appName":"Sonarr","version":"4.0.20.3014","instanceName":"`+name+`"}`), reflect.TypeFor[detect.StatusDoc]())
			want := "{\n  \"appName\": \"Sonarr\",\n  \"arrapiUnknownField\": 1,\n  \"version\": \"4.0.20.3014\"\n}\n"
			if got := written(t, r)["a/system-status.json"]; got != want {
				t.Fatalf("system-status.json = %q, want %q", got, want)
			}
		})
	}
}

func TestWriteHeadersKeepsOnlyTheVersion(t *testing.T) {
	r := fixturegen.NewRecording(rules)
	r.AddHeaders("a/series-404.headers", "4.0.20.3014")
	r.AddHeaders("a/missing.headers", "")
	files := written(t, r)
	if files["a/series-404.headers"] != "X-Application-Version: 4.0.20.3014\n" || files["a/missing.headers"] != "" {
		t.Fatalf("headers = %q, %q", files["a/series-404.headers"], files["a/missing.headers"])
	}
}

// The recording writes nothing when any scan finds a secret or deployment data, and
// its error names the file and the rule, never the value.
func TestWriteRefusesSecretsAndDeploymentData(t *testing.T) {
	const key = "s3cr3t-key-value"
	cases := map[string]string{
		"key":           key,
		"URL":           "see https://sonarr.example.invalid/x",
		"40-hex hash":   "0123456789abcdef0123456789abcdef01234567",
		"absolute path": "/config/sonarr.db",
		"windows path":  `C:\media\x.mkv`,
		"private":       "my-instance-name",
		"short private": "kids",
		"real size":     "size 1234567 bytes",
		"real date":     "at 2026-10-01T10:00:00Z",
	}
	for name, title := range cases {
		t.Run(name, func(t *testing.T) {
			r := plantedRecording(t)
			r.Secret(func(s string) bool { return strings.Contains(s, key) })
			r.Private("my-instance-name")
			r.AddJSON("a/title.json", map[string]any{"title": title}, reflect.TypeFor[series]())
			root := t.TempDir()
			n, err := r.Write(root)
			if err == nil {
				t.Fatalf("Write accepted a title holding %s", name)
			}
			if n != 0 || len(readTree(t, root)) != 0 {
				t.Fatal("a refused recording wrote files")
			}
			if strings.Contains(err.Error(), title) || !strings.Contains(err.Error(), "a/title.json") {
				t.Fatalf("error must name the file and not the value: %v", err)
			}
		})
	}
}

// A private string under 8 bytes could occur in public text by chance, so it is
// refused only as a whole string.
func TestWriteAllowsAShortPrivateStringInsidePublicText(t *testing.T) {
	r := plantedRecording(t)
	r.AddJSON("a/title.json", map[string]any{"title": "Shows for kids and grown-ups"}, reflect.TypeFor[series]())
	if _, err := r.Write(t.TempDir()); err != nil {
		t.Fatalf("Write refused public text holding a short private string: %v", err)
	}
}

func TestCheck(t *testing.T) {
	clean := map[string][]byte{
		"v4/system-status.json": []byte(`{"appName":"Sonarr","version":"4.0.20.3014","arrapiUnknownField":1}`),
		"v4/history-since.json": []byte(`[{"date":"2001-01-01T02:00:00Z","id":1,"eventType":"grabbed"}]`),
		"v5/history-since.json": []byte(`[{"date":"2001-01-01T02:00:00Z","data":{"guid":"guid-1","indexer":"indexer-1","nzbInfoUrl":"infourl-1",
			"releaseSource":"Rss","message":"message-1","arrapiUnknownField":"text-1"}},{"date":"2001-01-01T03:00:00Z","data":null}]`),
		"v4/files.json":         []byte(`[{"size":0,"path":"/tv/folder-1/Season 01/x.mkv"},{"size":1003000000,"path":"/movies/folder-1/x.mkv"},{"size":9223372036000000000}]`),
		"v4/series.json":        []byte(`[{"title":"Fate/Zero","relativePath":"Season 01/x.mkv","audioLanguages":"English / Japanese","t":"a /"}]`),
		"v4/series-404.headers": []byte("X-Application-Version: 4.0.20.3014\n"),
		"v5/missing.headers":    []byte(""),
	}
	if err := fixturegen.Check(clean); err != nil {
		t.Fatalf("Check refused clean fixtures: %v", err)
	}
	bad := map[string]map[string][]byte{
		"planted URL":               {"v4/series.json": []byte(`[{"title":"http://host.invalid"}]`)},
		"real-looking date":         {"v4/history-since.json": []byte(`[{"date":"2026-10-16T12:00:00Z"}]`)},
		"extra status field":        {"v4/system-status.json": []byte(`{"appName":"Sonarr","version":"4.0","instanceName":"x"}`)},
		"history data":              {"v4/history-since.json": []byte(`[{"date":"2001-01-01T00:00:00Z","data":{"downloadUrl":"x"}}]`)},
		"history data hash":         {"v4/history-since.json": []byte(`[{"date":"2001-01-01T00:00:00Z","data":{"torrentInfoHash":"x"}}]`)},
		"history data array":        {"v4/history-since.json": []byte(`[{"date":"2001-01-01T00:00:00Z","data":["x"]}]`)},
		"history data string":       {"v4/history-since.json": []byte(`[{"date":"2001-01-01T00:00:00Z","data":"x"}]`)},
		"non-synthetic size":        {"v4/files.json": []byte(`[{"size":1234567}]`)},
		"size off the step":         {"v4/files.json": []byte(`[{"size":1000000001}]`)},
		"path after a word":         {"v4/series.json": []byte(`[{"title":"Fate/Zero /config/x"}]`)},
		"path after a spaced slash": {"v4/series.json": []byte(`[{"title":"English / Japanese /config/x"}]`)},
		"absolute path":             {"v4/files.json": []byte(`[{"path":"/data/x.mkv"}]`)},
		"40-hex":                    {"v4/files.json": []byte(`[{"sceneName":"x-0123456789abcdef0123456789abcdef01234567"}]`)},
		"extra header line":         {"v4/series-404.headers": []byte("X-Application-Version: 4.0\nServer: Kestrel\n")},
		"unexpected file":           {"v4/notes.txt": []byte("x")},
		"not JSON":                  {"v4/series.json": []byte(`{`)},
		"real date as string":       {"v4/series.json": []byte(`[{"date":"2026-10-16"}]`)},
	}
	for name, files := range bad {
		t.Run(name, func(t *testing.T) {
			if err := fixturegen.Check(files); err == nil {
				t.Fatalf("Check accepted %s", name)
			}
		})
	}
	err := fixturegen.Check(bad["history data"])
	if refused, ok := errors.AsType[*fixturegen.RefusedError](err); !ok || !slices.Equal(refused.Findings,
		[]string{"v4/history-since.json: a history data member beyond the grab fields"}) {
		t.Errorf("Check(history data) = %v, want the one finding naming the grab fields", err)
	}
}

func TestCheckTreeOnPlantedCopy(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sonarr", "v4-api-v3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	status := filepath.Join(dir, "system-status.json")
	if err := os.WriteFile(status, []byte(`{"appName":"Sonarr","version":"4.0.20.3014","arrapiUnknownField":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixturegen.CheckTree(root); err != nil {
		t.Fatalf("CheckTree: %v", err)
	}
	if err := os.WriteFile(status, []byte(`{"appName":"Sonarr","version":"4.0","startupPath":"/app"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fixturegen.CheckTree(root); err == nil {
		t.Fatal("CheckTree accepted a planted status field")
	}
}

func TestSampleCoversEveryKind(t *testing.T) {
	recs := decode(t, `[{"id":1,"eventType":"grabbed"},{"id":2,"eventType":"grabbed"},{"id":3,"eventType":"deleted"},
		{"id":4,"eventType":"grabbed"},{"id":5,"eventType":"imported"},{"id":6,"eventType":"grabbed"}]`).([]any)
	got := render(t, fixturegen.Sample(recs, "eventType", 4))
	if want := `[{"eventType":"grabbed","id":1},{"eventType":"grabbed","id":2},{"eventType":"deleted","id":3},{"eventType":"imported","id":5}]`; got != want {
		t.Fatalf("Sample\n got %s\nwant %s", got, want)
	}
	for _, limit := range []int{len(recs), 10} {
		if got := fixturegen.Sample(recs, "eventType", limit); len(got) != len(recs) || &got[0] != &recs[0] {
			t.Fatalf("Sample within the bound %d = %d items, want recs itself", limit, len(got))
		}
	}
	if got := fixturegen.Sample(nil, "eventType", 0); got != nil {
		t.Fatalf("Sample(nil) = %#v, want nil", got)
	}
}

func TestSampleKeepsOnlyLimitKinds(t *testing.T) {
	recs := decode(t, `[{"id":1,"eventType":"a"},{"id":2,"eventType":"b"},{"id":3,"eventType":"c"},{"id":4,"eventType":"d"}]`).([]any)
	if got, want := render(t, fixturegen.Sample(recs, "eventType", 2)), `[{"eventType":"a","id":1},{"eventType":"b","id":2}]`; got != want {
		t.Fatalf("Sample\n got %s\nwant %s", got, want)
	}
}

func TestFind(t *testing.T) {
	l := decode(t, `[{"id":7,"tvdbId":1},{"id":8,"tvdbId":79525}]`).([]any)
	obj, ok := fixturegen.Find(l, "tvdbId", 79525)
	if !ok {
		t.Fatal("Find missed the series")
	}
	if id, _ := fixturegen.Int(obj["id"]); id != 8 {
		t.Fatalf("id = %d", id)
	}
	if _, ok := fixturegen.Find(l, "tvdbId", 2); ok {
		t.Fatal("Find found an absent id")
	}
}

// server answers each path with its header and body; a path absent from the map 404s
// with no header.
type server map[string]struct {
	version string
	body    string
	code    int
}

func (s server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a, ok := s[r.URL.RequestURI()]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if a.version != "" {
		w.Header().Set("X-Application-Version", a.version)
	}
	w.WriteHeader(a.code)
	_, _ = io.WriteString(w, a.body)
}

func sonarr4(extra server) server {
	s := server{
		"/api":                  {"4.0.20.3014", `{"current":"v3"}`, 200},
		"/api/v3/system/status": {"4.0.20.3014", `{"appName":"Sonarr","version":"4.0.20.3014"}`, 200},
	}
	maps.Copy(s, extra)
	return s
}

func detection(t *testing.T, h http.Handler) (*transport.Client, *transport.Detection) {
	t.Helper()
	return detectionKey(t, h, "test-key-5d1c")
}

func detectionKey(t *testing.T, h http.Handler, key string) (*transport.Client, *transport.Detection) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tc, err := transport.New(srv.URL, masked.NewSecret(key), transport.Config{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := detect.NewSession(tc, arrapi.AppSonarr, func(*transport.Detection) struct{} { return struct{}{} }).Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	return tc, d
}

func TestGetReadsOnTheDetection(t *testing.T) {
	tc, d := detection(t, sonarr4(server{
		"/api/v3/tag":    {"4.0.20.3014", `[{"id":1,"label":"x"}]`, 200},
		"/api/v3/series": {"5.0.0.2635", `[]`, 200},
	}))
	v, err := fixturegen.Get(t.Context(), tc, d, "/api/v3/tag", transport.MaxListBytes)
	if err != nil || render(t, v) != `[{"id":1,"label":"x"}]` {
		t.Fatalf("Get = %s, %v", render(t, v), err)
	}
	if _, err := fixturegen.Get(t.Context(), tc, d, "/api/v3/series", transport.MaxListBytes); err == nil {
		t.Fatal("Get accepted an answer from another server version")
	} else if _, ok := errors.AsType[*arrapi.ServerChangedError](err); !ok {
		t.Fatalf("Get error = %v, want *arrapi.ServerChangedError", err)
	}
}

func TestGetErrorChecksTheHeaderItExpects(t *testing.T) {
	ctx := t.Context()
	h := sonarr4(server{
		"/api/v3/series/9":               {"4.0.20.3014", `{"title":"Not Found","traceId":"00-x"}`, 404},
		"/api/v3/episodefile?seriesId=9": {"", `{"message":"Series with ID 9 does not exist"}`, 404},
		"/api/v3/series/8":               {"5.0.0.2635", ``, 404},
		"/api/v3/tag":                    {"4.0.20.3014", `[]`, 200},
	})

	tc, d := detection(t, h)
	a, err := fixturegen.GetError(ctx, tc, d, "/api/v3/series/9", true)
	if err != nil || a.Code != 404 || a.AppVersion != "4.0.20.3014" || render(t, a.Body) != `{"title":"Not Found","traceId":"00-x"}` {
		t.Fatalf("GetError = %+v, %v", a, err)
	}
	_, err = fixturegen.GetError(ctx, tc, d, "/api/v3/series/9", false)
	if want := "fixturegen: /api/v3/series/9: X-Application-Version present is true, the recording expects false"; err == nil || err.Error() != want {
		t.Fatalf("GetError = %v, want %q", err, want)
	}
	if _, err := fixturegen.GetError(ctx, tc, d, "/api/v3/tag", true); err == nil {
		t.Fatal("GetError accepted a success")
	}
	if _, err := fixturegen.GetError(ctx, tc, d, "/api/v3/series/8", true); err == nil {
		t.Fatal("GetError accepted an answer from another server version")
	}

	tc, d = detection(t, h)
	if _, err := fixturegen.GetError(ctx, tc, d, "/api/v3/episodefile?seriesId=9", true); err == nil {
		t.Fatal("GetError accepted a header-less answer its step expected with the header")
	}
	tc, d = detection(t, h)
	a, err = fixturegen.GetError(ctx, tc, d, "/api/v3/episodefile?seriesId=9", false)
	if err != nil || a.AppVersion != "" || render(t, a.Body) != `{"message":"Series with ID 9 does not exist"}` {
		t.Fatalf("GetError = %+v, %v", a, err)
	}
	// A header-less answer ends the detection, so no read follows on it.
	if _, err := fixturegen.Get(ctx, tc, d, "/api/v3/tag", transport.MaxListBytes); err == nil {
		t.Fatal("a read was sent on a detection a header-less answer ended")
	}
}

// TestGetErrorReadsTheRawBody pins that an error answer is recorded from its raw body,
// never the presented copy a key can change: a key "0" redacts the status number of
// the body, which still records as JSON projected onto ErrorDoc and passes the
// recorder's key check, and a body that is not JSON, or not read whole, fails the
// recording.
func TestGetErrorReadsTheRawBody(t *testing.T) {
	ctx := t.Context()
	const v = "4.1.21.3114"
	h := server{
		"/api":                  {v, `{"current":"v3"}`, 200},
		"/api/v3/system/status": {v, `{"appName":"Sonarr","version":"` + v + `"}`, 200},
		"/api/v3/series/9":      {v, `{"message":"Series 9 was not found","status":400}`, 404},
		"/api/v3/series/7":      {v, `{"message":`, 404},
		"/api/v3/series/6":      {v, `{"message":"` + strings.Repeat("y", 64<<10) + `"}`, 404},
		"/api/v3/series/4":      {v, " \r\n", 404},
	}
	tc, d := detectionKey(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/series/5" {
			w.Header().Set("X-Application-Version", v)
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message"`)
			return
		}
		h.ServeHTTP(w, r)
	}), "0")
	rec := fixturegen.NewRecording(rules)
	rec.Secret(tc.ContainsKey)
	r := fixturegen.NewReader(rec, tc, d, "a")
	r.Error(ctx, "series-9", "/api/v3/series/9", true)
	r.Error(ctx, "series-4", "/api/v3/series/4", true)
	if r.Err != nil {
		t.Fatalf("Error = %v, want both answers recorded", r.Err)
	}
	files := written(t, rec)
	if _, ok := files["a/series-4.json"]; ok || files["a/series-4.headers"] == "" {
		t.Errorf("files = %v, want headers alone for a body of blanks", slices.Sorted(maps.Keys(files)))
	}
	got := files["a/series-9.json"]
	var doc map[string]any
	if err := json.Unmarshal([]byte(got), &doc); err != nil {
		t.Fatalf("series-9.json = %q: %v", got, err)
	}
	if msg, ok := doc["message"].(string); !ok || msg == "" || msg == "Series 9 was not found" || doc["status"] != nil {
		t.Errorf("series-9.json = %q, want the message replaced by a pseudonym and the status member dropped", got)
	}
	for path, want := range map[string]string{
		"/api/v3/series/7": "fixturegen: /api/v3/series/7: the error body is not JSON",
		"/api/v3/series/6": "fixturegen: /api/v3/series/6: the error body was not read whole",
		"/api/v3/series/5": "fixturegen: /api/v3/series/5: the error body was not read whole",
	} {
		if _, err := fixturegen.GetError(ctx, tc, d, path, true); err == nil || err.Error() != want {
			t.Errorf("GetError(%s) = %v, want %q", path, err, want)
		}
	}
}

func TestGitleaksCountsFindings(t *testing.T) {
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks is not installed; the recorder requires it, CI's repo job scans the tree itself")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clean.json"), []byte(`{"title":"Code Geass"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := fixturegen.Gitleaks(t.Context(), dir, t.TempDir())
	if err != nil || n != 0 {
		t.Fatalf("clean tree: %d findings, %v", n, err)
	}
	// Built at run time, so the source holds no token-shaped literal.
	token := "ghp_" + strings.Repeat("aB3dE6gH9k", 4)[:36]
	if err := os.WriteFile(filepath.Join(dir, "leak.json"), []byte(`{"title":"`+token+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err = fixturegen.Gitleaks(t.Context(), dir, t.TempDir())
	if err != nil || n == 0 {
		t.Fatalf("planted token: %d findings, %v", n, err)
	}
}

// An answer whose declared member carries a value its DTO cannot decode fails the
// recording, so live drift never becomes a fixture the engine accepts.
func TestWriteRefusesAnAnswerItsDTOCannotDecode(t *testing.T) {
	cases := map[string]struct {
		typ    reflect.Type
		body   string
		member string
	}{
		"an object for a string":         {reflect.TypeFor[series](), `{"title": {"path": "/config/leak"}}`, "title"},
		"a string for an object":         {reflect.TypeFor[series](), `{"language": "/config/leak"}`, "language"},
		"an object for a list":           {reflect.TypeFor[series](), `{"seasons": {"a": "/config/leak"}}`, "seasons"},
		"a string for a list":            {reflect.TypeFor[series](), `{"tags": "/config/leak"}`, "tags"},
		"a string for an int":            {reflect.TypeFor[series](), `{"tvdbId": "/config/leak"}`, "tvdbId"},
		"a number for a string":          {reflect.TypeFor[series](), `{"title": 7}`, "title"},
		"a fraction for an int":          {reflect.TypeFor[series](), `{"id": 1.5}`, "id"},
		"a string for a bool, nested":    {reflect.TypeFor[series](), `{"seasons": [{"seasonNumber": 1}, {"monitored": "/config/leak"}]}`, "seasons[1].monitored"},
		"an object for a decoder member": {reflect.TypeFor[[]history](), `[{"eventType": {"leak": "/config/leak"}}]`, "[0].eventType"},
		"a value its decoder refuses":    {reflect.TypeFor[[]history](), `[{"date": 5}]`, "[0].date"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := plantedRecording(t)
			r.AddJSON("a/bad.json", decode(t, tc.body), tc.typ)
			root := t.TempDir()
			n, err := r.Write(root)
			if err == nil || n != 0 || len(readTree(t, root)) != 0 {
				t.Fatalf("Write = %d, %v; want a refusal and nothing written", n, err)
			}
			if !strings.Contains(err.Error(), "a/bad.json: member "+tc.member+":") || strings.Contains(err.Error(), "/config") {
				t.Fatalf("error must name the file and member %s, never the value: %v", tc.member, err)
			}
		})
	}
}

// A recording owns each top-level directory it writes: a file there it does not write
// is a stale answer, refused before anything is written.
func TestWriteRefusesStaleFixtures(t *testing.T) {
	root := t.TempDir()
	plant := func(name string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"title":"stale"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recording := func() *fixturegen.Recording {
		r := plantedRecording(t)
		r.AddJSON("c/deep/tags.json", decode(t, `[{"id": 3, "label": "private-label"}]`), reflect.TypeFor[[]tag]())
		return r
	}
	plant("c/old/series.json")
	plant("other/keep.json")
	n, err := recording().Write(root)
	if err == nil || n != 0 || !strings.Contains(err.Error(), "c/old/series.json: a stale fixture") {
		t.Fatalf("Write = %d, %v; want the stale file refused", n, err)
	}
	if got := slices.Sorted(maps.Keys(readTree(t, root))); !slices.Equal(got, []string{"c/old/series.json", "other/keep.json"}) {
		t.Fatalf("a refused recording changed the tree: %q", got)
	}
	if err := os.RemoveAll(filepath.Join(root, "c", "old")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := recording().Write(root); err != nil {
			t.Fatalf("Write over its own files: %v", err)
		}
	}
	if _, ok := readTree(t, root)["other/keep.json"]; !ok {
		t.Fatal("a directory the recording does not write was touched")
	}
}

func TestDecodeReadsExactlyOneValue(t *testing.T) {
	for in, ok := range map[string]bool{
		`{"a":1}`: true, "[1]\n \t": true, `1`: true,
		`1]`: false, `{"a":1}}`: false, `1 2`: false, `{} []`: false, ``: false, `{`: false,
	} {
		if _, err := fixturegen.Decode([]byte(in)); (err == nil) != ok {
			t.Errorf("Decode(%q) error = %v, want ok %t", in, err, ok)
		}
	}
}

func titles(t *testing.T, ts ...string) map[string][]byte {
	t.Helper()
	list := make([]map[string]string, 0, len(ts))
	for _, s := range ts {
		list = append(list, map[string]string{"title": s})
	}
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"v4/series.json": b}
}

func TestCheckFindsAPathAfterAnyBoundary(t *testing.T) {
	for name, title := range map[string]string{
		"a line feed":                    "line\n/config/private.db",
		"a carriage return":              "line\r/config/private.db",
		"a vertical tab":                 "line\v/config/private.db",
		"a no-break space":               "line\u00a0/config/private.db",
		"a non-ASCII quote":              "«/config/private.db»",
		"a closing bracket":              "(x)/config/private.db",
		"a non-ASCII segment":            "/données/x.db",
		"a non-ASCII start":              "/ébauche/x.db",
		"a symbol start":                 "/🔥Media/private.mkv",
		"a bracket start":                "/[media]/x.mkv",
		"a double slash root":            "//nas/share/x.mkv",
		"a UNC path":                     `\\nas\share\private`,
		"an extended path":               `\\?\C:\media\x.mkv`,
		"a device path":                  `\\.\pipe\sonarr`,
		"a root-relative path":           `see \media\x.mkv`,
		"a drive path":                   `C:\media\x.mkv`,
		"a drive root":                   `C:\`,
		"a forward drive path":           "C:/media/x.mkv",
		"a climb out of the tv root":     "/tv/../config/x.db",
		"a climb out of the movies root": "/movies/a/../../etc",
		"a climb after a space":          "/tv/folder-1/Season 01/../../../config",
		"a backslash climb":              `/tv/folder-1\..\..\config`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := fixturegen.Check(titles(t, title)); err == nil {
				t.Fatalf("Check accepted %q", title)
			}
		})
	}
	words := titles(t, "東京/大阪", "東京/Zero", "Fate/Zero", "English / Japanese", "a /", "AC/DC",
		"v1./b", "a_/b", "a-/b", "a~/b", `Season 01\x.mkv`, "Season 01/x.mkv", "/tv/folder-1/Season 01/x.mkv", "/movies/folder-1/x.mkv")
	if err := fixturegen.Check(words); err != nil {
		t.Fatalf("Check refused a slash inside or between words, after a name character, in a relative path or at a synthetic root: %v", err)
	}
}

// Check needs no recording: a committed error answer edited by hand to hold a server
// path is refused on its own.
func TestCheckRefusesAHandEditedErrorMessage(t *testing.T) {
	for name, msg := range map[string]string{
		"a POSIX path": `{"message":"Could not read /data/tv/x.mkv"}`,
		"a UNC path":   `{"message":"Could not read \\\\nas\\share\\x.mkv"}`,
	} {
		t.Run(name, func(t *testing.T) {
			err := fixturegen.Check(map[string][]byte{"sonarr/v5-api-v5/episodefile-missing-parent.json": []byte(msg)})
			want := "sonarr/v5-api-v5/episodefile-missing-parent.json: an absolute path outside the synthetic roots"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Check = %v, want it to name %q", err, want)
			}
		})
	}
}

func count(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

func refusal(t *testing.T, r *fixturegen.Recording) []string {
	t.Helper()
	root := t.TempDir()
	_, err := r.Write(root)
	refused, ok := errors.AsType[*fixturegen.RefusedError](err)
	if !ok {
		t.Fatalf("Write = %v, want a *RefusedError", err)
	}
	if len(readTree(t, root)) != 0 {
		t.Fatal("a refused recording wrote files")
	}
	return refused.Findings
}

// Each scan rule is one finding per file however many values it matches, and a file
// added twice stops neither the files after it nor their scans.
func TestWriteFindingsPerFile(t *testing.T) {
	t.Run("one finding per rule", func(t *testing.T) {
		r := plantedRecording(t)
		r.Secret(func(s string) bool { return strings.Contains(s, "k-one") })
		r.Secret(func(s string) bool { return strings.Contains(s, "k-two") })
		r.Private("first-instance", "second-instance")
		r.AddJSON("a/title.json", map[string]any{"title": "k-one k-two first-instance second-instance " +
			"1234567 " + plantedSize + " 2026-10-01T10:00:00Z " + plantedDate}, reflect.TypeFor[series]())
		findings := refusal(t, r)
		for _, rule := range []string{"holds a secret", "holds a deployment string", "holds a real file size", "holds a real history time"} {
			if n := count(findings, "a/title.json: "+rule); n != 1 {
				t.Errorf("%q found %d times, want once: %q", rule, n, findings)
			}
		}
	})
	t.Run("a file added twice", func(t *testing.T) {
		r := plantedRecording(t)
		r.Secret(func(s string) bool { return strings.Contains(s, "k-one") })
		r.AddJSON("a/dup.json", decode(t, `[{"id": 3}]`), reflect.TypeFor[[]tag]())
		r.AddJSON("a/dup.json", decode(t, `[{"id": 3}]`), reflect.TypeFor[[]tag]())
		r.AddJSON("a/z.json", map[string]any{"title": "k-one"}, reflect.TypeFor[series]())
		findings := refusal(t, r)
		if count(findings, "a/dup.json: added twice") != 1 || count(findings, "a/z.json: holds a secret") != 1 {
			t.Errorf("findings = %q, want the duplicate and the later file's secret", findings)
		}
	})
}

// A private string of 8 bytes or more is refused anywhere in a file, in its JSON
// escaped form too.
func TestWriteRefusesALongPrivateStringInsideText(t *testing.T) {
	for _, p := range []string{"abcdefgh", `inst"name`} {
		t.Run(p, func(t *testing.T) {
			r := plantedRecording(t)
			r.Private(p)
			r.AddJSON("a/title.json", map[string]any{"title": "see " + p + " here"}, reflect.TypeFor[series]())
			if findings := refusal(t, r); count(findings, "a/title.json: holds a deployment string") != 1 {
				t.Errorf("findings = %q, want the private string", findings)
			}
		})
	}
}

// A file's folder is its path with the relative path cut off, else the path's
// directory; the files of one folder share its pseudonym, and a member the answer
// lacks stays absent.
func TestWriteNamesFoldersByTheirFiles(t *testing.T) {
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/files.json", decode(t, `[
		{"id": 1, "relativePath": "Season 01/a.mkv", "path": "/media/tv/Show/Season 01/a.mkv"},
		{"id": 2, "relativePath": "Season 02/b.mkv", "path": "/media/tv/Show/Season 02/b.mkv"},
		{"id": 3, "relativePath": "renamed-c.mkv", "path": "/media/tv/Other/c.mkv"},
		{"id": 4, "relativePath": "renamed-d.mkv", "path": "/media/tv/Other/d.mkv"},
		{"id": 5}]`), reflect.TypeFor[[]file]())
	fs := list(t, written(t, r)["a/files.json"])
	var paths []any
	for _, f := range fs[:4] {
		paths = append(paths, f["path"])
	}
	want := []any{
		"/tv/folder-2/episode-file-1.mkv", "/tv/folder-2/episode-file-2.mkv",
		"/tv/folder-1/episode-file-3.mkv", "/tv/folder-1/episode-file-4.mkv",
	}
	if !slices.Equal(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
	for _, member := range []string{"path", "relativePath"} {
		if v, ok := fs[4][member]; ok {
			t.Errorf("a file without %s was written with %s %v", member, member, v)
		}
	}
}

// Only an ID rule's id owns the counts its object encloses.
func TestWriteCountsFilesOnlyUnderAnIDOwner(t *testing.T) {
	type owner struct {
		Statistics stats `json:"statistics"`
		ID         int   `json:"id"`
	}
	r := fixturegen.NewRecording(fixturegen.Rules{
		reflect.TypeFor[owner](): {"id": {Kind: fixturegen.Size, Role: "series"}},
		reflect.TypeFor[stats](): {"episodeFileCount": {Kind: fixturegen.FileCount, Role: "series"}},
	})
	r.AddJSON("a/owner.json", decode(t, `{"id": 7, "statistics": {"episodeFileCount": 3}}`), reflect.TypeFor[owner]())
	r.Carries("a", 7, 5)
	var got owner
	if err := json.Unmarshal([]byte(written(t, r)["a/owner.json"]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Statistics.EpisodeFileCount != 1 {
		t.Errorf("episodeFileCount = %d, want 1: a Size id owns nothing", got.Statistics.EpisodeFileCount)
	}
}

// A directory the stale check cannot read stops Write before it writes any file.
// A top-level name held by a file is itself a stale fixture.
func TestWriteRefusesAFileWhereItWritesADirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/tags.json", decode(t, `[{"id": 3}]`), reflect.TypeFor[[]tag]())
	n, err := r.Write(root)
	if refused, ok := errors.AsType[*fixturegen.RefusedError](err); !ok || n != 0 || !slices.Contains(refused.Findings, "a: a stale fixture this recording does not write") {
		t.Fatalf("Write = %d, %v; want the file a refused as stale", n, err)
	}
}

func TestWriteStopsWhenTheStaleCheckFails(t *testing.T) {
	r := fixturegen.NewRecording(rules)
	r.AddJSON("a/tags.json", decode(t, `[{"id": 3}]`), reflect.TypeFor[[]tag]())
	r.AddJSON(strings.Repeat("b", 300)+"/tags.json", decode(t, `[{"id": 4}]`), reflect.TypeFor[[]tag]())
	root := t.TempDir()
	if _, err := r.Write(root); err == nil {
		t.Fatal("Write succeeded with a top-level name no file system holds")
	}
	if got := readTree(t, root); len(got) != 0 {
		t.Fatalf("Write wrote %q before failing", slices.Sorted(maps.Keys(got)))
	}
}

func TestProjectRefusesAMapAndKeepsAnArray(t *testing.T) {
	type doc struct {
		M map[string]int `json:"m"`
		A [2]int         `json:"a"`
	}
	_, err := fixturegen.Project(decode(t, `{"m": {"x": 1}}`), reflect.TypeFor[doc]())
	if want := "fixturegen: member m: a map, which fixturegen does not project"; err == nil || err.Error() != want {
		t.Errorf("Project(map) = %v, want %q", err, want)
	}
	if got, want := render(t, project(t, decode(t, `{"a": [1, 2]}`), reflect.TypeFor[doc]())), `{"a":[1,2],"arrapiUnknownField":1}`; got != want {
		t.Errorf("Project(array) = %s, want %s", got, want)
	}
}

// A Reader adds each answer it read; its first failure stops every later call, which
// sends nothing and adds nothing.
func TestReaderStopsAtItsFirstFailure(t *testing.T) {
	var sent atomic.Int32
	h := sonarr4(server{
		"/api/v3/series":   {"4.0.20.3014", `[{"id":7,"title":"T"}]`, 200},
		"/api/v3/series/9": {"4.0.20.3014", `{"message":"m"}`, 404},
		"/api/v3/series/8": {"4.0.20.3014", ``, 404},
	})
	tc, d := detection(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		h.ServeHTTP(w, r)
	}))
	ctx := t.Context()
	rec := fixturegen.NewRecording(rules)
	r := fixturegen.NewReader(rec, tc, d, "a")
	l := r.List(ctx, "/api/v3/series")
	r.Add("series.json", l, reflect.TypeFor[[]series]())
	if obj := r.Find(l, "id", 7); obj == nil || obj["title"] != "T" {
		t.Fatalf("Find = %v", obj)
	}
	r.Error(ctx, "series-9", "/api/v3/series/9", true)
	r.Error(ctx, "series-8", "/api/v3/series/8", true)
	if r.Err != nil {
		t.Fatalf("Err = %v", r.Err)
	}
	if obj := r.Find(l, "id", 99); obj != nil || r.Err == nil || r.Err.Error() != "fixturegen: a: no item has id 99" {
		t.Fatalf("Find(99) = %v, Err = %v", obj, r.Err)
	}
	failed, before := r.Err, sent.Load()
	if r.Get(ctx, "/api/v3/series", transport.MaxListBytes) != nil || r.List(ctx, "/api/v3/series") != nil ||
		r.Read(ctx, "late.json", "/api/v3/series", transport.MaxListBytes, reflect.TypeFor[[]series]()) != nil ||
		r.Find(l, "id", 7) != nil {
		t.Error("a failed Reader returned an answer")
	}
	r.Error(ctx, "series-8b", "/api/v3/series/8", true)
	r.Add("late2.json", l, reflect.TypeFor[[]series]())
	if sent.Load() != before || r.Err != failed {
		t.Errorf("a failed Reader sent %d requests, Err = %v", sent.Load()-before, r.Err)
	}
	got := slices.Sorted(maps.Keys(written(t, rec)))
	if want := []string{"a/series-8.headers", "a/series-9.headers", "a/series-9.json", "a/series.json"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}
