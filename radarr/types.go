package radarr

import (
	"fmt"
	"strconv"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arr"
)

// Movie is one movie.
type Movie struct {
	File             *MovieFile // nil if it has none
	Title            string
	Folder           string // as Radarr sees it; the movie has it before it has a file
	OriginalLanguage string // as Radarr names it, such as "English"; "" if it does not know
	IDs              ExternalIDs
	AlternateTitles  []string
	Tags             []int
	ID               int
	Year             int
	HasFile          bool
}

// WebURL is the movie's page in Radarr's web interface under baseURL, or "" without a
// baseURL or a TMDB number. A user and password in baseURL are dropped.
func (m *Movie) WebURL(baseURL string) string {
	if m.IDs.TMDB < 1 {
		return ""
	}
	return arr.Page(baseURL, "movie", strconv.Itoa(m.IDs.TMDB))
}

// ExternalIDs are the numbers of a movie elsewhere, 0 or "" if Radarr has none.
type ExternalIDs struct {
	IMDb string // "tt" and digits
	TMDB int
}

// MovieFile is the file of a movie.
type MovieFile struct {
	MediaInfo    *arrapi.MediaInfo // nil if Radarr has not looked into the file
	Revision     *arrapi.Revision  // nil if Radarr has none
	RelativePath string
	Path         string
	SceneName    string
	ReleaseGroup string
	ID           int
	Size         int64
}

// EventType is what an event of the history is, with Radarr's own numbers, which are
// not Sonarr's. 0 is one that is not known here.
type EventType int

// The events of Radarr. It uses 2 and 5 no more.
const (
	EventGrabbed          EventType = 1
	EventDownloadImported EventType = 3
	EventDownloadFailed   EventType = 4
	EventFileDeleted      EventType = 6
	EventFolderImported   EventType = 7
	EventFileRenamed      EventType = 8
	EventDownloadIgnored  EventType = 9
)

// eventWords are the events as Radarr writes them, by their numbers.
var eventWords = []arr.Word{
	EventGrabbed: "grabbed", EventDownloadImported: "downloadFolderImported", EventDownloadFailed: "downloadFailed",
	EventFileDeleted: "movieFileDeleted", EventFolderImported: "movieFolderImported", EventFileRenamed: "movieFileRenamed",
	EventDownloadIgnored: "downloadIgnored",
}

func (e EventType) String() string {
	if e > 0 && int(e) < len(eventWords) && eventWords[e] != "" {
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
	Indexer     string // EventGrabbed, and when a download failed or was ignored
	InfoURL     string // EventGrabbed: the release's page at its indexer
	Message     string // why a download failed or was ignored
	EventType   EventType
	ID          int
	MovieID     int
}

func eventOf(r *HistoryRecord) EventType { return r.EventType }

// QueueItem is one download, or one release Radarr holds back.
type QueueItem struct {
	Title          string
	DownloadID     string // the download client's id; "" for a release held back
	DownloadClient string
	State          arrapi.DownloadState // "" for a release held back or a state not known here
	Messages       []arrapi.StatusMessage
	MovieID        int   // 0 if Radarr does not know the movie
	Size           int64 // in bytes, 0 if not known
	SizeLeft       int64
}

// Release is a release an indexer offers, with Radarr's judgement. It has no download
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
	Size                int64 // in bytes
	IndexerID           int
	MappedMovieID       int  // 0 if Radarr takes it for no movie
	Approved            bool // Radarr would grab it by itself
	TemporarilyRejected bool // Radarr would wait
	Rejected            bool // Radarr would not; Rejections says why
}
