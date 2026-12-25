// Package sonarr reads a Sonarr server: Sonarr 4 over its API v3 and Sonarr 5 over
// its API v5, with the same types from both. The first call finds out which one
// answers. docs/data-model.md says what each of the two leaves out.
package sonarr

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arr"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

// Client is one Sonarr server. Make it with [New]. It is safe for concurrent use.
type Client struct{ server *arr.Server }

// New is the Sonarr server at address: http or https, with the path of its URL base
// setting, such as /sonarr, if it has one. A refused address is [rest.ErrAddress] and
// a refused key [arrapi.ErrKey]; neither error repeats what it refuses. Nothing is
// sent: to try an address and a key before they are saved, call [Client.Info].
//
// client carries the requests, such as httpclient.New(30*time.Second), and bounds one
// try; put the budget of a whole call on its context. It must not try again by itself.
// opts change how a read is tried again, three times unless they say so. A search for
// releases, a rescan and a grab are sent once.
func New(address string, key masked.Secret, client *http.Client, opts ...httpclient.Option) (*Client, error) {
	server, err := arr.Connect(arr.Sonarr, address, key, client, opts, arrapi.APIv5, arrapi.APIv3)
	if err != nil {
		return nil, err
	}
	return &Client{server: server}, nil
}

// Unencrypted reports whether the key crosses a network in the clear: http to
// anything but this machine or a container beside it. Say so once in the log.
func (c *Client) Unencrypted() bool { return c.server.Unencrypted() }

// Info asks the server afresh which one it is. An answer that is no Sonarr 4 or 5 is a
// *[rest.AnswerError] with the Field "/appName" or "/version". Ask before and after a
// long reading: if Version, API or Started differ, the server was changed or
// restarted meanwhile, so read again.
func (c *Client) Info(ctx context.Context) (arrapi.Info, error) { return c.server.Info(ctx) }

// Series reads every series.
func (c *Client) Series(ctx context.Context) ([]Series, error) {
	t := c.server.Ask(ctx)
	return arr.List(ctx, t, rest.Request{Route: "/series"}, seriesOf(t))
}

// SeriesByID reads one series. It is false only if Sonarr says that it has none with
// that id: a 404 is checked with a second request, since a proxy can write one too.
func (c *Client) SeriesByID(ctx context.Context, id int) (Series, bool, error) {
	if err := arr.CheckID("series id", id); err != nil {
		return Series{}, false, err
	}
	t := c.server.Ask(ctx)
	return arr.One(ctx, t, "/series", id, seriesOf(t), func(w *seriesRow) int { return w.ID })
}

// Episodes reads every episode of a series, Episode.File nil. Sonarr sends an empty
// list, too, for a series it does not have.
func (c *Client) Episodes(ctx context.Context, seriesID int) ([]Episode, error) {
	return c.episodes(ctx, seriesID, false)
}

// EpisodesWithFiles is [Client.Episodes] with Episode.File set where there is one.
func (c *Client) EpisodesWithFiles(ctx context.Context, seriesID int) ([]Episode, error) {
	return c.episodes(ctx, seriesID, true)
}

func (c *Client) episodes(ctx context.Context, seriesID int, withFiles bool) ([]Episode, error) {
	q, err := ofSeries(seriesID)
	if err != nil {
		return nil, err
	}
	t := c.server.Ask(ctx)
	switch {
	case !withFiles:
	case t.Speaks(arrapi.APIv5): // which does not know the other name and would send no file
		q.Set("includeSubresources", "episodeFile")
	default:
		q.Set("includeEpisodeFile", "true")
	}
	return arr.List(ctx, t, rest.Request{Route: "/episode", Query: q}, func(w *episodeRow) (Episode, arr.Flaw) {
		e, flaw := w.episode()
		if flaw == (arr.Flaw{}) && e.SeriesID != seriesID {
			flaw = arr.Flaw{Field: "seriesId", Text: "it is another series than asked for"}
		}
		return e, flaw
	})
}

// EpisodeFiles reads every episode file of a series. A series Sonarr does not have is
// a 404.
func (c *Client) EpisodeFiles(ctx context.Context, seriesID int) ([]EpisodeFile, error) {
	q, err := ofSeries(seriesID)
	if err != nil {
		return nil, err
	}
	return arr.List(ctx, c.server.Ask(ctx), rest.Request{Route: "/episodefile", Query: q}, (*fileRow).file)
}

// HistorySince reads every event from since on, to the second, the oldest first, and
// keeps those of events if any are given. Sonarr leaves out the events of a series or
// an episode it has no more.
func (c *Client) HistorySince(ctx context.Context, since time.Time, events ...EventType) ([]HistoryRecord, error) {
	records, err := arr.List(ctx, c.server.Ask(ctx), arr.Since(since), (*historyRow).record)
	return arr.Keep(records, err, eventOf, events)
}

// HistoryForSeries reads every event of a series, the newest first, and keeps those
// of events if any are given. A series Sonarr does not have is a 404.
func (c *Client) HistoryForSeries(ctx context.Context, seriesID int, events ...EventType) ([]HistoryRecord, error) {
	q, err := ofSeries(seriesID)
	if err != nil {
		return nil, err
	}
	records, err := arr.List(ctx, c.server.Ask(ctx), rest.Request{Route: "/history/series", Query: q}, (*historyRow).record)
	return arr.Keep(records, err, eventOf, events)
}

// Queue reads the whole queue: every download Sonarr follows at its download clients,
// whether it knows the series or not, and every release it holds back. Sonarr asks
// its clients about once a minute, and 5 seconds after a grab.
func (c *Client) Queue(ctx context.Context) ([]QueueItem, error) {
	items, err := arr.List(ctx, c.server.Ask(ctx), rest.Request{Route: "/queue/details"}, (*queueRow).item)
	if err != nil {
		return nil, err
	}
	return oneEach(items), nil
}

// Tags reads every tag.
func (c *Client) Tags(ctx context.Context) ([]arrapi.Tag, error) {
	return arr.Tags(ctx, c.server.Ask(ctx))
}

// RootFolders reads the path of every root folder.
func (c *Client) RootFolders(ctx context.Context) ([]string, error) {
	return arr.RootFolders(ctx, c.server.Ask(ctx))
}

// Poster reads the poster of a series in its full size, with the key, so that nobody
// else needs it. It is false only if Sonarr says that it has none.
func (c *Client) Poster(ctx context.Context, seriesID int) (arrapi.Cover, bool, error) {
	if err := arr.CheckID("series id", seriesID); err != nil {
		return arrapi.Cover{}, false, err
	}
	return arr.Poster(ctx, c.server.Ask(ctx), seriesID)
}

// RescanSeries asks Sonarr to look at the files of a series again. It is sent once,
// and no error means queued: Sonarr also takes the id of a series it does not have.
func (c *Client) RescanSeries(ctx context.Context, seriesID int) error {
	return arr.Rescan(ctx, c.server, "RescanSeries", "seriesId", seriesID)
}

// SeasonReleases searches every indexer of Sonarr for one season, 0 for the
// specials, and gives what they offer, the best first. It is sent once, since each
// search counts at the indexers, and can take minutes: use a Client whose http.Client
// gives it the time.
func (c *Client) SeasonReleases(ctx context.Context, seriesID, season int) ([]Release, error) {
	q, err := ofSeries(seriesID)
	if err != nil {
		return nil, err
	}
	if season < 0 {
		return nil, arr.Refuse("season", "must be 0 or more")
	}
	q.Set("seasonNumber", strconv.Itoa(season))
	return c.releases(ctx, q)
}

// EpisodeReleases is [Client.SeasonReleases] for one episode.
func (c *Client) EpisodeReleases(ctx context.Context, episodeID int) ([]Release, error) {
	if err := arr.CheckID("episode id", episodeID); err != nil {
		return nil, err
	}
	return c.releases(ctx, url.Values{"episodeId": {strconv.Itoa(episodeID)}})
}

func (c *Client) releases(ctx context.Context, q url.Values) ([]Release, error) {
	t := c.server.AskAfresh(ctx)
	r := rest.Request{Route: "/release", Query: q, Once: true}
	if t.Speaks(arrapi.APIv5) {
		return arr.List(ctx, t, r, (*releaseRowV5).release)
	}
	return arr.List(ctx, t, r, (*releaseRowV4).release)
}

// Grab asks Sonarr to download a release of a search it ran in the last 30 minutes,
// by the release's GUID and IndexerID. It is sent once. A refusal is a
// *[arrapi.GrabError] and nothing was grabbed; the same holds for [rest.ErrNotSent].
// After any other error the release may have been grabbed.
func (c *Client) Grab(ctx context.Context, guid string, indexerID int) error {
	return arr.Grab(ctx, c.server, guid, indexerID)
}

func ofSeries(id int) (url.Values, error) {
	return url.Values{"seriesId": {strconv.Itoa(id)}}, arr.CheckID("series id", id)
}
