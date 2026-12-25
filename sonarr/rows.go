package sonarr

import (
	"slices"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arr"
)

// The rows as Sonarr writes them. One type stands for both versions where they
// differ in a few names only: what a version does not send stays empty, and the test
// against the documents of both says which names those are (schemadrift_internal_test.go).
// Sonarr 4 is its branch v4-develop, never the API v3 of its branch develop, which is
// that of Sonarr 5.

type seriesRow struct {
	Title            string                 `json:"title"`
	OriginalTitle    string                 `json:"originalTitle"`
	TitleSlug        string                 `json:"titleSlug"`
	Path             string                 `json:"path"`
	IMDbID           string                 `json:"imdbId"`
	SeasonType       string                 `json:"seasonType"`
	OriginalLanguage arr.Named              `json:"originalLanguage"`
	Language         arr.Named              `json:"language"`
	SeasonTypes      arr.Rows[orderRow]     `json:"seasonTypes"`
	Translations     arr.Rows[titleRow]     `json:"translations"`
	AlternateTitles  arr.Rows[arr.TitleRow] `json:"alternateTitles"`
	Tags             arr.Rows[int]          `json:"tags"`
	AniListIDs       arr.Rows[int]          `json:"aniListIds"`
	Statistics       struct {
		EpisodeFileCount int `json:"episodeFileCount"`
	} `json:"statistics"`
	ID     int `json:"id"`
	Year   int `json:"year"`
	TVDBID int `json:"tvdbId"`
	TMDBID int `json:"tmdbId"`
}

type orderRow struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type titleRow struct {
	Title    string    `json:"title"`
	Language arr.Named `json:"language"`
}

// seriesOf reads a series of the server t talks to.
func seriesOf(t arr.Talk) func(*seriesRow) (Series, arr.Flaw) {
	return func(w *seriesRow) (Series, arr.Flaw) {
		if w.ID < 1 {
			return Series{}, arr.Missing("id")
		}
		order := w.order()
		if t.Speaks(arrapi.APIv3) {
			// Sonarr 5 goes on answering over its old API v3, with numbers of any
			// order. Only this name, which Sonarr 4 does not have, tells after an update.
			if w.SeasonType != "" {
				return Series{}, arr.Flaw{Field: "seasonType", Text: "Sonarr 4 does not send it; the server was updated"}
			}
			order = Order{Type: official, Official: true} // Sonarr 4 knows no other
		}
		slices.Sort(w.AniListIDs)
		var translations []Translation
		for _, r := range w.Translations {
			translations = append(translations, Translation{Title: r.Title, Language: r.Language.Name})
		}
		return Series{
			Title: w.Title, OriginalTitle: w.OriginalTitle, Language: w.Language.Name, OriginalLanguage: w.OriginalLanguage.Name,
			TitleSlug: w.TitleSlug, Folder: w.Path, Order: order, Translations: translations, AlternateTitles: arr.Titles(w.AlternateTitles),
			Tags: w.Tags, IDs: ExternalIDs{IMDb: w.IMDbID, AniList: w.AniListIDs, TVDB: w.TVDBID, TMDB: w.TMDBID},
			ID: w.ID, Year: w.Year, FileCount: w.Statistics.EpisodeFileCount,
		}, arr.Flaw{}
	}
}

const official = "official"

func (w *seriesRow) order() Order {
	if w.SeasonType == "" { // not known, and so never the aired one
		return Order{}
	}
	o := Order{Type: w.SeasonType, Official: w.SeasonType == official}
	if i := slices.IndexFunc(w.SeasonTypes, func(r orderRow) bool { return r.Type == o.Type }); i >= 0 {
		o.Name = w.SeasonTypes[i].Name
	}
	return o
}

type episodeRow struct {
	EpisodeFile           *fileRow `json:"episodeFile"`
	Title                 string   `json:"title"`
	AirDate               string   `json:"airDate"`
	ID                    int      `json:"id"`
	SeriesID              int      `json:"seriesId"`
	TVDBID                int      `json:"tvdbId"`
	EpisodeFileID         int      `json:"episodeFileId"`
	SeasonNumber          int      `json:"seasonNumber"`
	EpisodeNumber         int      `json:"episodeNumber"`
	AbsoluteEpisodeNumber int      `json:"absoluteEpisodeNumber"`
	HasFile               bool     `json:"hasFile"`
}

func (w *episodeRow) episode() (Episode, arr.Flaw) {
	if w.ID < 1 {
		return Episode{}, arr.Missing("id")
	}
	e := Episode{
		Title: w.Title, AirDate: w.AirDate, ID: w.ID, SeriesID: w.SeriesID, Season: w.SeasonNumber, Number: w.EpisodeNumber,
		Absolute: w.AbsoluteEpisodeNumber, TVDBID: w.TVDBID, FileID: w.EpisodeFileID, HasFile: w.HasFile,
	}
	if w.EpisodeFile != nil {
		file, flaw := w.EpisodeFile.file()
		if flaw != (arr.Flaw{}) {
			return Episode{}, arr.Flaw{Field: "episodeFile/" + flaw.Field, Text: flaw.Text}
		}
		if file.ID != w.EpisodeFileID {
			return Episode{}, arr.Flaw{Field: "episodeFile/id", Text: "it is another file than episodeFileId says"}
		}
		e.File = &file
	}
	return e, arr.Flaw{}
}

type fileRow struct {
	arr.FileRow

	SeasonNumber int `json:"seasonNumber"`
}

func (w *fileRow) file() (EpisodeFile, arr.Flaw) {
	return EpisodeFile{
		MediaInfo: w.Media(), Revision: w.Revision(), RelativePath: w.RelativePath, Path: w.Path, SceneName: w.SceneName,
		ReleaseGroup: w.ReleaseGroup, ID: w.ID, Season: w.SeasonNumber, Size: w.Size,
	}, w.Flaw()
}

type historyRow struct {
	arr.HistoryRow

	SeriesID  int `json:"seriesId"`
	EpisodeID int `json:"episodeId"`
}

func (w *historyRow) record() (HistoryRecord, arr.Flaw) {
	if w.ID < 1 {
		return HistoryRecord{}, arr.Missing("id")
	}
	return HistoryRecord{
		Date: w.Date, DownloadID: w.DownloadID, SourceTitle: w.SourceTitle, GUID: w.Data.GUID, Indexer: w.Data.Indexer,
		InfoURL: w.Data.InfoURL, Message: w.Data.Message, EventType: EventType(w.Event(eventWords)),
		ID: w.ID, SeriesID: w.SeriesID, EpisodeID: w.EpisodeID,
	}, arr.Flaw{}
}

type queueRow struct {
	arr.QueueRow

	EpisodeIDs arr.Rows[int] `json:"episodeIds"` // Sonarr 5
	EpisodeID  int           `json:"episodeId"`  // Sonarr 4
	SeriesID   int           `json:"seriesId"`
}

func (w *queueRow) item() (QueueItem, arr.Flaw) {
	episodes := []int(w.EpisodeIDs)
	if w.EpisodeID > 0 {
		episodes = append(episodes, w.EpisodeID)
	}
	return QueueItem{
		Title: w.Title, DownloadID: w.DownloadID, DownloadClient: w.DownloadClient, State: w.State(), Messages: w.Messages(),
		EpisodeIDs: episodes, SeriesID: w.SeriesID, Size: arr.Bytes(w.Size), SizeLeft: arr.Bytes(w.SizeLeft),
	}, arr.Flaw{}
}

// releaseRowV4 has everything of a release beside each other. Neither row names the
// download and the magnet link, so that no key in them is ever read.
type releaseRowV4 struct {
	arr.ReleaseRow
	mappedRow
}

type releaseRowV5 struct {
	ParsedInfo struct {
		Quality arr.QualityRow `json:"quality"`
	} `json:"parsedInfo"`
	Release  arr.OfferRow `json:"release"`
	Decision struct {
		Rejections arr.Rows[struct {
			Message string `json:"message"`
		}] `json:"rejections"`
		arr.VerdictRow
	} `json:"decision"`
	mappedRow
}

type mappedRow struct {
	MappedEpisodeInfo arr.Rows[struct {
		ID                    int `json:"id"`
		SeasonNumber          int `json:"seasonNumber"`
		EpisodeNumber         int `json:"episodeNumber"`
		AbsoluteEpisodeNumber int `json:"absoluteEpisodeNumber"`
	}] `json:"mappedEpisodeInfo"`
	MappedSeriesID int `json:"mappedSeriesId"`
}

func (w *releaseRowV4) release() (Release, arr.Flaw) {
	return w.of(&w.OfferRow, w.VerdictRow, w.Quality, w.Rejections), arr.Flaw{}
}

func (w *releaseRowV5) release() (Release, arr.Flaw) {
	reasons := make([]string, 0, len(w.Decision.Rejections))
	for _, r := range w.Decision.Rejections {
		reasons = append(reasons, r.Message)
	}
	return w.of(&w.Release, w.Decision.VerdictRow, w.ParsedInfo.Quality, reasons), arr.Flaw{}
}

func (w *mappedRow) of(offer *arr.OfferRow, verdict arr.VerdictRow, quality arr.QualityRow, reasons []string) Release {
	r := Release{
		GUID: offer.GUID, Indexer: offer.Indexer, Title: offer.Title, Quality: quality.Quality.Name, InfoHash: offer.InfoHash,
		InfoURL: offer.InfoURL, Rejections: reasons, Size: offer.Size, IndexerID: offer.IndexerID, MappedSeriesID: w.MappedSeriesID,
		Approved: verdict.Approved, TemporarilyRejected: verdict.TemporarilyRejected, Rejected: verdict.Rejected,
	}
	for _, e := range w.MappedEpisodeInfo {
		r.MappedEpisodes = append(r.MappedEpisodes, ReleaseEpisode{
			ID: e.ID, SeasonNumber: e.SeasonNumber, EpisodeNumber: e.EpisodeNumber, Absolute: e.AbsoluteEpisodeNumber,
		})
	}
	return r
}
