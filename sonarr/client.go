package sonarr

import (
	"context"
	"slices"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/detect"
	"github.com/cplieger/arrapi/v4/internal/sincedate"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/core/masked"
)

// Client reads one Sonarr server. It is safe for concurrent use.
type Client struct {
	t  *transport.Client
	s  *detect.Session[engine]
	v4 sonarrV4APIv3
	v5 sonarrV5APIv5
}

// New reads baseURL with httpclient.ParseBaseURL, http allowed, and checks key (not empty or whitespace; only letters,
// digits, '.', '_' and '-', as every key the server generates is). It makes no request
// and starts no goroutine. A refusal matches arrapi.ErrConfig and names
// the rule, never the URL or the key; for the URL it holds an *httpclient.BaseURLError.
// The address of a page below /settings, /system, /activity, /wanted or /add, such as
// http://sonarr:8989/settings/general, is taken for the server's. Any other path is a prefix.
func New(baseURL string, key masked.Secret, opts ...Option) (*Client, error) {
	var o options
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		opt(&o)
	}
	t, err := transport.New(baseURL, key, o.cfg)
	if err != nil {
		return nil, err
	}
	c := &Client{t: t, v4: sonarrV4APIv3{t: t}, v5: sonarrV5APIv5{t: t}}
	c.s = detect.NewSession(t, arrapi.AppSonarr, c.engine)
	return c, nil
}

// engine names the engine that reads d's API; detection yields only APIv3 at major 4
// and APIv5 for Sonarr.
func (c *Client) engine(d *transport.Detection) engine {
	if d.API == arrapi.APIv5 {
		return c.v5
	}
	return c.v4
}

// Close releases idle connections; it is idempotent.
func (c *Client) Close() { c.t.Close() }

// via runs one read's attempts: Session.Read for a Client, Session.ReadPinned for a Pinned.
type via func(context.Context, func(context.Context, *transport.Detection, engine) transport.Result) error

// read runs one read through v and returns the value of the call's last attempt when
// err is nil (the zero value when that attempt reported the resource absent).
func read[T any](ctx context.Context, v via, f func(context.Context, *transport.Detection, engine) (T, transport.Result)) (T, error) {
	var out T
	err := v(ctx, func(ctx context.Context, d *transport.Detection, e engine) transport.Result {
		var r transport.Result
		out, r = f(ctx, d, e)
		return r
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

// Series returns every series in the library.
func (c *Client) Series(ctx context.Context) ([]Series, error) { return readSeries(ctx, c.s.Read) }

// SeriesByID returns the series with id; (zero, false, nil) when the server has none.
// An id below 1 is an error before anything is sent, as in every call that takes one.
func (c *Client) SeriesByID(ctx context.Context, id int) (Series, bool, error) {
	return readSeriesByID(ctx, c.s.Read, id)
}

// Episodes returns the series' episodes, Episode.File nil.
func (c *Client) Episodes(ctx context.Context, seriesID int) ([]Episode, error) {
	return readEpisodes(ctx, c.s.Read, seriesID, false)
}

// EpisodesWithFiles returns the series' episodes with Episode.File set where HasFile.
func (c *Client) EpisodesWithFiles(ctx context.Context, seriesID int) ([]Episode, error) {
	return readEpisodes(ctx, c.s.Read, seriesID, true)
}

// EpisodeFiles returns the series' episode files.
func (c *Client) EpisodeFiles(ctx context.Context, seriesID int) ([]EpisodeFile, error) {
	return readEpisodeFiles(ctx, c.s.Read, seriesID)
}

// HistorySince returns, in one request, every history record dated in the second of
// since or later, oldest first, keeping only the listed types when any are given;
// EventType(0) matches nothing. To continue from the last record's Date, skip the
// records already known by ID: those of that second come again. Sonarr inner-joins each
// record with its series and its episode, so a deleted series' or episode's records are
// not returned: they vanish with it, and a later call never brings them back.
func (c *Client) HistorySince(ctx context.Context, since time.Time, types ...EventType) ([]HistoryRecord, error) {
	return readHistorySince(ctx, c.s.Read, since, types)
}

// HistoryForSeries returns, in one request, every history record of the series,
// newest first, keeping only the listed types when any are given; EventType(0) matches
// nothing. Sonarr inner-joins each record with its episode, so a deleted episode's
// records are not returned. The answer does not page: a history over the list cap
// (64 MiB, about 70,000 records of 900 bytes) is an *arrapi.ResponseTooLargeError. A
// series Sonarr does not have is an *arrapi.StatusError with Code 404.
func (c *Client) HistoryForSeries(ctx context.Context, seriesID int, types ...EventType) ([]HistoryRecord, error) {
	return readHistoryForSeries(ctx, c.s.Read, seriesID, types)
}

// Commands returns, in one request, every command Sonarr holds in memory: those queued
// or running, and those that ended within the last 5 to 10 minutes, in Sonarr's order
// (queued and running first, then by priority), not by time. A Sonarr restart empties
// the list.
func (c *Client) Commands(ctx context.Context) ([]Command, error) {
	return readCommands(ctx, c.s.Read)
}

// Queue returns, in one request, Sonarr's whole queue: every download Sonarr tracks at
// its download clients, matched to a series or not, and every release it holds back
// (a delay profile, an unavailable client), which has no DownloadID. Each download is
// one item on Sonarr 4 and on Sonarr 5 alike (a held-back release is not, QueueItem).
// Sonarr refreshes it from its clients about once a minute, and 5 seconds after a grab.
func (c *Client) Queue(ctx context.Context) ([]QueueItem, error) { return readQueue(ctx, c.s.Read) }

// Tags returns every tag.
func (c *Client) Tags(ctx context.Context) ([]arrapi.Tag, error) { return readTags(ctx, c.s.Read) }

// RootFolders returns the path of every root folder.
func (c *Client) RootFolders(ctx context.Context) ([]string, error) {
	return readRootFolders(ctx, c.s.Read)
}

func readSeries(ctx context.Context, v via) ([]Series, error) {
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]Series, transport.Result) {
		return e.series(ctx, d)
	})
}

func readSeriesByID(ctx context.Context, v via, id int) (Series, bool, error) {
	if id < 1 {
		return Series{}, false, errSeriesID
	}
	type found struct {
		s  Series
		ok bool
	}
	f, err := read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) (found, transport.Result) {
		s, r := e.seriesByID(ctx, d, id)
		return found{s, r.Accepted()}, r
	})
	return f.s, f.ok, err
}

func readEpisodes(ctx context.Context, v via, seriesID int, withFiles bool) ([]Episode, error) {
	if seriesID < 1 {
		return nil, errSeriesID
	}
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]Episode, transport.Result) {
		return e.episodes(ctx, d, seriesID, withFiles)
	})
}

func readEpisodeFiles(ctx context.Context, v via, seriesID int) ([]EpisodeFile, error) {
	if seriesID < 1 {
		return nil, errSeriesID
	}
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]EpisodeFile, transport.Result) {
		return e.episodeFiles(ctx, d, seriesID)
	})
}

func readHistorySince(ctx context.Context, v via, since time.Time, types []EventType) ([]HistoryRecord, error) {
	recs, err := read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]HistoryRecord, transport.Result) {
		return e.historySince(ctx, d, since)
	})
	start := sincedate.Start(since)
	recs = slices.DeleteFunc(recs, func(r HistoryRecord) bool { return r.Date.Before(start) })
	return keepTypes(recs, err, types)
}

func readHistoryForSeries(ctx context.Context, v via, seriesID int, types []EventType) ([]HistoryRecord, error) {
	if seriesID < 1 {
		return nil, errSeriesID
	}
	recs, err := read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]HistoryRecord, transport.Result) {
		return e.historyForSeries(ctx, d, seriesID)
	})
	return keepTypes(recs, err, types)
}

// keepTypes filters in arrapi: the since, series and movie routes take at most one eventType.
func keepTypes(recs []HistoryRecord, err error, types []EventType) ([]HistoryRecord, error) {
	if err != nil || len(types) == 0 {
		return recs, err
	}
	return slices.DeleteFunc(recs, func(r HistoryRecord) bool {
		return r.EventType == 0 || !slices.Contains(types, r.EventType)
	}), nil
}

func readCommands(ctx context.Context, v via) ([]Command, error) {
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]Command, transport.Result) {
		return e.commands(ctx, d)
	})
}

func readQueue(ctx context.Context, v via) ([]QueueItem, error) {
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]QueueItem, transport.Result) {
		return e.queue(ctx, d)
	})
}

func readTags(ctx context.Context, v via) ([]arrapi.Tag, error) {
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]arrapi.Tag, transport.Result) {
		return e.tags(ctx, d)
	})
}

func readRootFolders(ctx context.Context, v via) ([]string, error) {
	return read(ctx, v, func(ctx context.Context, d *transport.Detection, e engine) ([]string, transport.Result) {
		return e.rootFolders(ctx, d)
	})
}
