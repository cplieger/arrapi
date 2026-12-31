package radarr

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

// Client reads one Radarr server. It is safe for concurrent use.
type Client struct {
	t *transport.Client
	s *detect.Session[radarrAPIv3]
}

// New reads baseURL with httpclient.ParseBaseURL, http allowed, and checks key (not empty or whitespace; only letters,
// digits, '.', '_' and '-', as every key the server generates is). It makes no request
// and starts no goroutine. A refusal matches arrapi.ErrConfig and names
// the rule, never the URL or the key; for the URL it holds an *httpclient.BaseURLError.
// The address of a page below /settings, /system, /activity, /wanted or /add, such as
// http://radarr:7878/settings/general, is taken for the server's. Any other path is a prefix.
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
	e := radarrAPIv3{t: t}
	return &Client{t: t, s: detect.NewSession(t, arrapi.AppRadarr, func(*transport.Detection) radarrAPIv3 { return e })}, nil
}

// Close releases idle connections; it is idempotent.
func (c *Client) Close() { c.t.Close() }

// read runs one read through the session and returns the value of the call's last
// attempt when err is nil (the zero value when that attempt reported the resource absent).
func read[T any](ctx context.Context, c *Client, f func(context.Context, *transport.Detection, radarrAPIv3) (T, transport.Result)) (T, error) {
	var out T
	err := c.s.Read(ctx, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) transport.Result {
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

// Movies returns every movie in the library.
func (c *Client) Movies(ctx context.Context) ([]Movie, error) {
	return read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]Movie, transport.Result) {
		return e.movies(ctx, d)
	})
}

// MovieByID returns the movie with id; (zero, false, nil) when the server has none. An
// id below 1 is an error before anything is sent, as in every call that takes one.
func (c *Client) MovieByID(ctx context.Context, id int) (Movie, bool, error) {
	if id < 1 {
		return Movie{}, false, errMovieID
	}
	type found struct {
		m  Movie
		ok bool
	}
	f, err := read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) (found, transport.Result) {
		m, r := e.movieByID(ctx, d, id)
		return found{m, r.Accepted()}, r
	})
	return f.m, f.ok, err
}

// HistorySince returns, in one request, every history record dated in the second of
// since or later, oldest first, keeping only the listed types when any are given;
// EventType(0) matches nothing. To continue from the last record's Date, skip the
// records already known by ID: those of that second come again. Radarr inner-joins each
// record with its movie, so a deleted movie's records are not returned: they vanish with
// it, and a later call never brings them back.
func (c *Client) HistorySince(ctx context.Context, since time.Time, types ...EventType) ([]HistoryRecord, error) {
	recs, err := read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]HistoryRecord, transport.Result) {
		return e.historySince(ctx, d, since)
	})
	start := sincedate.Start(since)
	recs = slices.DeleteFunc(recs, func(r HistoryRecord) bool { return r.Date.Before(start) })
	return keepTypes(recs, err, types)
}

// HistoryForMovie returns, in one request, every history record of the movie, newest
// first, keeping only the listed types when any are given; EventType(0) matches nothing.
// Radarr inner-joins each record with its movie, so a movie Radarr does not have has no
// records and no error. The answer does not page: a history over the list cap (64 MiB,
// about 70,000 records of 900 bytes) is an *arrapi.ResponseTooLargeError.
func (c *Client) HistoryForMovie(ctx context.Context, movieID int, types ...EventType) ([]HistoryRecord, error) {
	if movieID < 1 {
		return nil, errMovieID
	}
	recs, err := read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]HistoryRecord, transport.Result) {
		return e.historyForMovie(ctx, d, movieID)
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

// Commands returns, in one request, every command Radarr holds in memory: those queued
// or running, and those that ended within the last 5 to 10 minutes, in Radarr's order
// (queued and running first, then by priority), not by time. A Radarr restart empties
// the list.
func (c *Client) Commands(ctx context.Context) ([]Command, error) {
	return read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]Command, transport.Result) {
		return e.commands(ctx, d)
	})
}

// Queue returns, in one request, Radarr's whole queue: every download Radarr tracks at
// its download clients, matched to a movie or not, and every release it holds back (a
// delay profile, an unavailable client), which has no DownloadID. Each download is one
// item. Radarr refreshes it from its clients about once a minute, and 5 seconds after a
// grab.
func (c *Client) Queue(ctx context.Context) ([]QueueItem, error) {
	return read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]QueueItem, transport.Result) {
		return e.queue(ctx, d)
	})
}

// Tags returns every tag.
func (c *Client) Tags(ctx context.Context) ([]arrapi.Tag, error) {
	return read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]arrapi.Tag, transport.Result) {
		return e.tags(ctx, d)
	})
}

// RootFolders returns the path of every root folder.
func (c *Client) RootFolders(ctx context.Context) ([]string, error) {
	return read(ctx, c, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) ([]string, transport.Result) {
		return e.rootFolders(ctx, d)
	})
}
