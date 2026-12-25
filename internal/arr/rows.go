package arr

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
)

// Rows is a list that refuses null in the place of an item, which would read as
// season 0 or as a tag without a number. A null in the place of the list is none.
type Rows[T any] []T

// UnmarshalJSONFrom reads r.
func (r *Rows[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	*r = nil
	if dec.PeekKind() == 'n' {
		return dec.SkipValue()
	}
	var items []*T
	if err := json.UnmarshalDecode(dec, &items); err != nil {
		return err
	}
	*r = make(Rows[T], len(items))
	for i, item := range items {
		if item == nil {
			return &json.SemanticError{JSONKind: 'n', GoType: reflect.TypeFor[T]()}
		}
		(*r)[i] = *item
	}
	return nil
}

// Word is a word of a fixed set. Both servers write a value outside the set as a
// number; that and null are "".
type Word string

// UnmarshalJSON reads w.
func (w *Word) UnmarshalJSON(b []byte) error {
	*w = ""
	if k := jsontext.Value(b).Kind(); k == '0' || k == 'n' {
		return nil
	}
	return json.Unmarshal(b, (*string)(w))
}

// TagRow is a TagResource.
type TagRow struct {
	Label string `json:"label"`
	ID    int    `json:"id"`
}

// RootFolderRow is a RootFolderResource.
type RootFolderRow struct {
	Path string `json:"path"`
}

// CommandAnswer is what a server says to a command it queued.
type CommandAnswer struct {
	ID int `json:"id"`
}

// GrabRow is what a grab sends, the two values the server keeps a search result by,
// and what comes back.
type GrabRow struct {
	GUID      string `json:"guid"`
	IndexerID int    `json:"indexerId"`
}

// Named is a language, a quality or anything else of which the name counts.
type Named struct {
	Name string `json:"name"`
}

// TitleRow is another title of a series or movie.
type TitleRow struct {
	Title string `json:"title"`
}

// Titles are the titles that are not empty.
func Titles(rows Rows[TitleRow]) []string {
	var out []string
	for _, r := range rows {
		if r.Title != "" {
			out = append(out, r.Title)
		}
	}
	return out
}

// FileRow is what Sonarr and Radarr both say of a file.
type FileRow struct {
	Quality struct {
		Revision *struct {
			Version  int  `json:"version"`
			IsRepack bool `json:"isRepack"`
		} `json:"revision"`
	} `json:"quality"`
	MediaInfo    *MediaInfoRow `json:"mediaInfo"`
	RelativePath string        `json:"relativePath"`
	Path         string        `json:"path"`
	SceneName    string        `json:"sceneName"`
	ReleaseGroup string        `json:"releaseGroup"`
	ID           int           `json:"id"`
	Size         int64         `json:"size"`
}

// Flaw is what makes f unusable.
func (f *FileRow) Flaw() Flaw {
	switch {
	case f.ID < 1:
		return Missing("id")
	case f.Path == "":
		return Missing("path")
	}
	return Flaw{}
}

// Revision is the file's revision, nil if the server has none.
func (f *FileRow) Revision() *arrapi.Revision {
	if r := f.Quality.Revision; r != nil {
		return &arrapi.Revision{Version: r.Version, IsRepack: r.IsRepack}
	}
	return nil
}

// Media is what the server found in the file, nil if it did not look.
func (f *FileRow) Media() *arrapi.MediaInfo {
	if f.MediaInfo == nil {
		return nil
	}
	return &arrapi.MediaInfo{VideoCodec: f.MediaInfo.VideoCodec, AudioLanguages: f.MediaInfo.languages()}
}

// MediaInfoRow is a MediaInfoResource. Sonarr 4 writes the languages in one text, such
// as "jpn/eng", Sonarr 5 one stream each, and Radarr both.
type MediaInfoRow struct {
	VideoCodec     string `json:"videoCodec"`
	AudioLanguages string `json:"audioLanguages"`
	AudioStreams   Rows[struct {
		Language string `json:"language"`
	}] `json:"audioStreams"`
}

func (m *MediaInfoRow) languages() []string {
	var all []string
	for _, s := range m.AudioStreams {
		all = append(all, s.Language)
	}
	if len(all) == 0 {
		all = strings.Split(m.AudioLanguages, "/")
	}
	var out []string
	for _, l := range all {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && l != "und" {
			out = append(out, l)
		}
	}
	return out
}

// HistoryRow is what Sonarr and Radarr both say of an event.
type HistoryRow struct {
	Date        time.Time `json:"date"`
	DownloadID  string    `json:"downloadId"`
	SourceTitle string    `json:"sourceTitle"`
	Data        struct {
		GUID    string `json:"guid"`
		Indexer string `json:"indexer"`
		InfoURL string `json:"nzbInfoUrl"`
		Message string `json:"message"`
	} `json:"data"`
	EventType Word `json:"eventType"`
	ID        int  `json:"id"`
}

// Event is the number of the event in words, which has them by number; 0 if it is not
// among them.
func (h *HistoryRow) Event(words []Word) int {
	return max(slices.Index(words, h.EventType), 0) // an empty word is number 0
}

// QueueRow is what Sonarr and Radarr both say of a download.
type QueueRow struct {
	Title                string `json:"title"`
	DownloadID           string `json:"downloadId"`
	DownloadClient       string `json:"downloadClient"`
	TrackedDownloadState Word   `json:"trackedDownloadState"`
	StatusMessages       Rows[struct {
		Title    string       `json:"title"`
		Messages Rows[string] `json:"messages"`
	}] `json:"statusMessages"`
	Size     float64 `json:"size"`
	SizeLeft float64 `json:"sizeleft"` // sizeLeft in API v5; upper and lower case are one here
}

// State is the state, "" if it is none of arrapi's.
func (q *QueueRow) State() arrapi.DownloadState {
	switch s := arrapi.DownloadState(q.TrackedDownloadState); s {
	case arrapi.DownloadDownloading, arrapi.DownloadImportBlocked, arrapi.DownloadImportPending, arrapi.DownloadImporting,
		arrapi.DownloadImported, arrapi.DownloadFailedPending, arrapi.DownloadFailed, arrapi.DownloadIgnored:
		return s
	}
	return ""
}

// Messages are the server's notes, nil if there are none.
func (q *QueueRow) Messages() []arrapi.StatusMessage {
	if len(q.StatusMessages) == 0 {
		return nil
	}
	out := make([]arrapi.StatusMessage, 0, len(q.StatusMessages))
	for _, m := range q.StatusMessages {
		out = append(out, arrapi.StatusMessage{Title: m.Title, Messages: m.Messages})
	}
	return out
}

// Bytes is a size of the queue, which the servers write as a number with a point.
func Bytes(v float64) int64 {
	if v >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(math.Round(max(v, 0)))
}

// OfferRow is what an indexer says of a release. The download and the magnet link are
// not here, so that no key in them is ever read.
type OfferRow struct {
	GUID      string `json:"guid"`
	Indexer   string `json:"indexer"`
	Title     string `json:"title"`
	InfoHash  string `json:"infoHash"`
	InfoURL   string `json:"infoUrl"`
	Size      int64  `json:"size"`
	IndexerID int    `json:"indexerId"`
}

// VerdictRow is what the server thinks of a release.
type VerdictRow struct {
	Approved            bool `json:"approved"`
	TemporarilyRejected bool `json:"temporarilyRejected"`
	Rejected            bool `json:"rejected"`
}

// QualityRow is the quality of a release.
type QualityRow struct {
	Quality Named `json:"quality"`
}

// ReleaseRow is a release as API v3 writes it, all in one.
type ReleaseRow struct {
	OfferRow
	VerdictRow

	Quality    QualityRow   `json:"quality"`
	Rejections Rows[string] `json:"rejections"`
}
