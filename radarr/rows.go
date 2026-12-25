package radarr

import (
	"github.com/cplieger/arrapi/v4/internal/arr"
)

// The rows as Radarr writes them: its branch develop, src/Radarr.Api.V3.

type movieRow struct {
	MovieFile        *arr.FileRow           `json:"movieFile"`
	Title            string                 `json:"title"`
	IMDbID           string                 `json:"imdbId"`
	Path             string                 `json:"path"`
	OriginalLanguage arr.Named              `json:"originalLanguage"`
	AlternateTitles  arr.Rows[arr.TitleRow] `json:"alternateTitles"`
	Tags             arr.Rows[int]          `json:"tags"`
	ID               int                    `json:"id"`
	Year             int                    `json:"year"`
	TMDBID           int                    `json:"tmdbId"`
	HasFile          bool                   `json:"hasFile"`
}

func (w *movieRow) movie() (Movie, arr.Flaw) {
	if w.ID < 1 {
		return Movie{}, arr.Missing("id")
	}
	m := Movie{
		Title: w.Title, Folder: w.Path, OriginalLanguage: w.OriginalLanguage.Name, IDs: ExternalIDs{IMDb: w.IMDbID, TMDB: w.TMDBID},
		AlternateTitles: arr.Titles(w.AlternateTitles), Tags: w.Tags, ID: w.ID, Year: w.Year, HasFile: w.HasFile,
	}
	if f := w.MovieFile; f != nil {
		if flaw := f.Flaw(); flaw != (arr.Flaw{}) {
			return Movie{}, arr.Flaw{Field: "movieFile/" + flaw.Field, Text: flaw.Text}
		}
		m.File = &MovieFile{
			MediaInfo: f.Media(), Revision: f.Revision(), RelativePath: f.RelativePath, Path: f.Path, SceneName: f.SceneName,
			ReleaseGroup: f.ReleaseGroup, ID: f.ID, Size: f.Size,
		}
	}
	return m, arr.Flaw{}
}

type historyRow struct {
	arr.HistoryRow

	MovieID int `json:"movieId"`
}

func (w *historyRow) record() (HistoryRecord, arr.Flaw) {
	if w.ID < 1 {
		return HistoryRecord{}, arr.Missing("id")
	}
	return HistoryRecord{
		Date: w.Date, DownloadID: w.DownloadID, SourceTitle: w.SourceTitle, GUID: w.Data.GUID, Indexer: w.Data.Indexer,
		InfoURL: w.Data.InfoURL, Message: w.Data.Message, EventType: EventType(w.Event(eventWords)), ID: w.ID, MovieID: w.MovieID,
	}, arr.Flaw{}
}

type queueRow struct {
	arr.QueueRow

	MovieID int `json:"movieId"`
}

func (w *queueRow) item() (QueueItem, arr.Flaw) {
	return QueueItem{
		Title: w.Title, DownloadID: w.DownloadID, DownloadClient: w.DownloadClient, State: w.State(), Messages: w.Messages(),
		MovieID: w.MovieID, Size: arr.Bytes(w.Size), SizeLeft: arr.Bytes(w.SizeLeft),
	}, arr.Flaw{}
}

type releaseRow struct {
	arr.ReleaseRow

	MappedMovieID int `json:"mappedMovieId"`
}

func (w *releaseRow) release() (Release, arr.Flaw) {
	return Release{
		GUID: w.GUID, Indexer: w.Indexer, Title: w.Title, Quality: w.Quality.Quality.Name, InfoHash: w.InfoHash, InfoURL: w.InfoURL,
		Rejections: w.Rejections, Size: w.Size, IndexerID: w.IndexerID, MappedMovieID: w.MappedMovieID,
		Approved: w.Approved, TemporarilyRejected: w.TemporarilyRejected, Rejected: w.Rejected,
	}, arr.Flaw{}
}
