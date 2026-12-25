package arrapi

import "time"

// API is the version of a server's API.
type API string

// The versions read here.
const (
	APIv3 API = "v3" // Sonarr 4 and Radarr
	APIv5 API = "v5" // Sonarr 5
)

// Info is what a server says of itself.
type Info struct {
	Version string // such as "5.0.0.2941"
	API     API    // what the client speaks with it
	// Name is the instance name of its settings, "Sonarr" or "Radarr" unless
	// somebody changed it. Two servers can have the same.
	Name string
	// Started is when the server's process began. While it stays the same, so did
	// the server and its database. Another value says nothing: every restart
	// gives one. It is zero if the server did not say.
	Started time.Time
	// DataFolder is where the server keeps its database, as it sees the path.
	// Every container of one image has the same.
	DataFolder string
}

// Revision is the revision of a release the server wrote down when it imported the
// file: Version 1 is the first one; a v2 in the name, PROPER or REPACK raises it.
type Revision struct {
	Version  int
	IsRepack bool
}

// MediaInfo is what the server found when it looked into a file.
type MediaInfo struct {
	VideoCodec string
	// AudioLanguages has the language of every audio track that names one, in
	// their order, in lower case, repeats kept. A track without one, or with
	// "und", is left out, so an index here is no track number.
	AudioLanguages []string
}

// Cover is a picture as the server sent it.
type Cover struct {
	ContentType string // such as "image/jpeg", read from the picture itself
	Data        []byte
}

// DownloadState is how far a download in the queue is, in the server's own words.
type DownloadState string

// The states both servers write.
const (
	DownloadDownloading   DownloadState = "downloading"
	DownloadImportBlocked DownloadState = "importBlocked" // finished, and not imported without a person
	DownloadImportPending DownloadState = "importPending"
	DownloadImporting     DownloadState = "importing"
	DownloadImported      DownloadState = "imported"
	DownloadFailedPending DownloadState = "failedPending" // failed, and the server has not dealt with it yet
	DownloadFailed        DownloadState = "failed"
	DownloadIgnored       DownloadState = "ignored"
)

// StatusMessage is a note of the server on a download, such as why it is not
// imported: often a file's name as the title, and the reasons.
type StatusMessage struct {
	Title    string
	Messages []string
}
