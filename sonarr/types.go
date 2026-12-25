package sonarr

import (
	"fmt"
	"slices"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arr"
)

// Series is one series.
type Series struct {
	Title            string // Sonarr 5: in Language
	OriginalTitle    string // Sonarr 5
	Language         string // Sonarr 5: the language of its data, as Sonarr names it, such as "English"
	OriginalLanguage string // as Sonarr names it, "" if it does not know
	TitleSlug        string
	Folder           string // as Sonarr sees it
	Order            Order
	Translations     []Translation // Sonarr 5
	AlternateTitles  []string
	Tags             []int
	IDs              ExternalIDs
	ID               int
	Year             int
	FileCount        int // episodes with a file; one file with two episodes counts twice
}

// WebURL is the series' page in Sonarr's web interface under baseURL, or "" if one of
// the two is missing. A user and password in baseURL are dropped.
func (s *Series) WebURL(baseURL string) string { return arr.Page(baseURL, "series", s.TitleSlug) }

// ExternalIDs are the numbers of a series elsewhere, 0 or "" if Sonarr has none.
type ExternalIDs struct {
	IMDb    string // "tt" and digits
	AniList []int  // Sonarr 5, the lowest first
	TVDB    int
	TMDB    int
}

// Order is the order a series is numbered in. The same Type stands for different
// orders in different series, so compare Name.
type Order struct {
	Type     string // Sonarr's word, such as "official", "dvd" or "alttwo"; "" if not known
	Name     string // such as "DVD Order"; "" from Sonarr 4, and until Sonarr 5 has refreshed the series
	Official bool   // the numbers are those of TheTVDB's aired order
}

// Translation is a title in another language.
type Translation struct{ Title, Language string }

// Episode is one episode.
type Episode struct {
	File     *EpisodeFile // only from EpisodesWithFiles
	Title    string
	AirDate  string // where the series airs, such as "2006-10-05"; "" if not aired
	ID       int
	SeriesID int
	Season   int // in Series.Order
	Number   int // in Series.Order
	Absolute int // 0 if there is none, and in every order but the aired one
	TVDBID   int // 0 if not known; Sonarr learns it when it refreshes the series
	FileID   int // 0 without a file; the episodes of one file have the same
	HasFile  bool
}

// EpisodeFile is one file with one or more episodes.
type EpisodeFile struct {
	MediaInfo    *arrapi.MediaInfo // nil if Sonarr has not looked into the file
	Revision     *arrapi.Revision  // nil if Sonarr has none
	RelativePath string
	Path         string
	SceneName    string
	ReleaseGroup string
	ID           int
	Season       int // in Series.Order
	Size         int64
}

// EventType is what an event of the history is, with Sonarr's own numbers. 0 is one
// that is not known here.
type EventType int

// The events of Sonarr 4 and 5.
const (
	EventGrabbed          EventType = 1
	EventFolderImported   EventType = 2
	EventDownloadImported EventType = 3
	EventDownloadFailed   EventType = 4
	EventFileDeleted      EventType = 5
	EventFileRenamed      EventType = 6
	EventDownloadIgnored  EventType = 7
)

// eventWords are the events as Sonarr writes them, by their numbers.
var eventWords = []arr.Word{
	EventGrabbed: "grabbed", EventFolderImported: "seriesFolderImported", EventDownloadImported: "downloadFolderImported",
	EventDownloadFailed: "downloadFailed", EventFileDeleted: "episodeFileDeleted", EventFileRenamed: "episodeFileRenamed",
	EventDownloadIgnored: "downloadIgnored",
}

func (e EventType) String() string {
	if e > 0 && int(e) < len(eventWords) {
		return string(eventWords[e])
	}
	return fmt.Sprintf("EventType(%d)", int(e))
}

// HistoryRecord is one event. A GUID can be a link with somebody's passkey in it, so
// log neither that nor InfoURL.
type HistoryRecord struct {
	Date        time.Time
	DownloadID  string // the download client's id; the queue and every later event of the download have the same
	SourceTitle string // the release's name, or the file's path when it was deleted or renamed
	GUID        string // EventGrabbed: the release's id at its indexer
	Indexer     string // EventGrabbed; from Sonarr 5 also when a download failed or was ignored
	InfoURL     string // EventGrabbed: the release's page at its indexer
	Message     string // why a download failed or was ignored
	EventType   EventType
	ID          int
	SeriesID    int
	EpisodeID   int // a season pack has one record per episode, all with one DownloadID
}

func eventOf(r *HistoryRecord) EventType { return r.EventType }

// QueueItem is one download, or one release Sonarr holds back. Sonarr 4 has one item
// per episode for a release it holds back, Sonarr 5 one for all.
type QueueItem struct {
	Title          string
	DownloadID     string // the download client's id; "" for a release held back
	DownloadClient string
	State          arrapi.DownloadState // "" for a release held back or a state not known here
	Messages       []arrapi.StatusMessage
	EpisodeIDs     []int
	SeriesID       int   // 0 if Sonarr does not know the series
	Size           int64 // in bytes, 0 if not known
	SizeLeft       int64
}

// Release is a release an indexer offers, with Sonarr's judgement. It has no download
// link, since that can hold a key. A GUID can be a link with a passkey in it, so log
// neither that nor InfoURL.
type Release struct {
	GUID                string // with IndexerID, what Grab takes
	Indexer             string
	Title               string
	Quality             string // such as "Bluray-1080p"
	InfoHash            string // "" from Usenet and from indexers that send none
	InfoURL             string // the release's page at its indexer
	Rejections          []string
	MappedEpisodes      []ReleaseEpisode // what Sonarr takes it for
	Size                int64            // in bytes
	IndexerID           int
	MappedSeriesID      int  // 0 if Sonarr takes it for no series
	Approved            bool // Sonarr would grab it by itself
	TemporarilyRejected bool // Sonarr would wait
	Rejected            bool // Sonarr would not; Rejections says why
}

// ReleaseEpisode is an episode of a release, numbered in Series.Order.
type ReleaseEpisode struct {
	ID, SeasonNumber, EpisodeNumber int
	Absolute                        int // 0 if there is none
}

// oneEach makes one item of the rows Sonarr 4 writes for the episodes of one
// download. Sonarr 5 has one row for it already.
func oneEach(rows []QueueItem) []QueueItem {
	type download struct{ client, id string }
	at := map[download]int{}
	out := rows[:0]
	for _, r := range rows {
		d := download{r.DownloadClient, r.DownloadID}
		i, ok := at[d]
		if !ok {
			if d.id != "" {
				at[d] = len(out)
			}
			out = append(out, r)
			continue
		}
		for _, id := range r.EpisodeIDs {
			if !slices.Contains(out[i].EpisodeIDs, id) {
				out[i].EpisodeIDs = append(out[i].EpisodeIDs, id)
			}
		}
	}
	return out
}
