// Package radarr reads a Radarr server over its API v3.
package radarr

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

// Client is one Radarr server. Make it with [New]. It is safe for concurrent use.
type Client struct{ server *arr.Server }

// New is the Radarr server at address: http or https, with the path of its URL base
// setting, such as /radarr, if it has one. A refused address is [rest.ErrAddress] and
// a refused key [arrapi.ErrKey]; neither error repeats what it refuses. Nothing is
// sent: to try an address and a key before they are saved, call [Client.Info].
//
// client carries the requests, such as httpclient.New(30*time.Second), and bounds one
// try; put the budget of a whole call on its context. It must not try again by itself.
// opts change how a read is tried again, three times unless they say so. A search for
// releases, a rescan and a grab are sent once.
func New(address string, key masked.Secret, client *http.Client, opts ...httpclient.Option) (*Client, error) {
	server, err := arr.Connect(arr.Radarr, address, key, client, opts, arrapi.APIv3)
	if err != nil {
		return nil, err
	}
	return &Client{server: server}, nil
}

// Unencrypted reports whether the key crosses a network in the clear: http to
// anything but this machine or a container beside it. Say so once in the log.
func (c *Client) Unencrypted() bool { return c.server.Unencrypted() }

// Info asks the server afresh which one it is. An answer that is not Radarr's is a
// *[rest.AnswerError] with the Field "/appName" or "/version".
func (c *Client) Info(ctx context.Context) (arrapi.Info, error) { return c.server.Info(ctx) }

// Movies reads every movie.
func (c *Client) Movies(ctx context.Context) ([]Movie, error) {
	return arr.List(ctx, c.server.Ask(ctx), rest.Request{Route: "/movie"}, (*movieRow).movie)
}

// MovieByID reads one movie. It is false only if Radarr says that it has none with
// that id: a 404 is checked with a second request, since a proxy can write one too.
func (c *Client) MovieByID(ctx context.Context, id int) (Movie, bool, error) {
	if err := arr.CheckID("movie id", id); err != nil {
		return Movie{}, false, err
	}
	return arr.One(ctx, c.server.Ask(ctx), "/movie", id, (*movieRow).movie, func(w *movieRow) int { return w.ID })
}

// HistorySince reads every event from since on, to the second, the oldest first, and
// keeps those of events if any are given. Radarr leaves out the events of a movie it
// has no more.
func (c *Client) HistorySince(ctx context.Context, since time.Time, events ...EventType) ([]HistoryRecord, error) {
	records, err := arr.List(ctx, c.server.Ask(ctx), arr.Since(since), (*historyRow).record)
	return arr.Keep(records, err, eventOf, events)
}

// HistoryForMovie reads every event of a movie, the newest first, and keeps those of
// events if any are given. Radarr sends an empty list, too, for a movie it does not
// have.
func (c *Client) HistoryForMovie(ctx context.Context, movieID int, events ...EventType) ([]HistoryRecord, error) {
	if err := arr.CheckID("movie id", movieID); err != nil {
		return nil, err
	}
	r := rest.Request{Route: "/history/movie", Query: ofMovie(movieID)}
	records, err := arr.List(ctx, c.server.Ask(ctx), r, (*historyRow).record)
	return arr.Keep(records, err, eventOf, events)
}

// Queue reads the whole queue: every download Radarr follows at its download clients,
// whether it knows the movie or not, and every release it holds back. Radarr asks its
// clients about once a minute, and 5 seconds after a grab.
func (c *Client) Queue(ctx context.Context) ([]QueueItem, error) {
	return arr.List(ctx, c.server.Ask(ctx), rest.Request{Route: "/queue/details"}, (*queueRow).item)
}

// Tags reads every tag.
func (c *Client) Tags(ctx context.Context) ([]arrapi.Tag, error) {
	return arr.Tags(ctx, c.server.Ask(ctx))
}

// RootFolders reads the path of every root folder.
func (c *Client) RootFolders(ctx context.Context) ([]string, error) {
	return arr.RootFolders(ctx, c.server.Ask(ctx))
}

// Poster reads the poster of a movie in its full size, with the key, so that nobody
// else needs it. It is false only if Radarr says that it has none.
func (c *Client) Poster(ctx context.Context, movieID int) (arrapi.Cover, bool, error) {
	if err := arr.CheckID("movie id", movieID); err != nil {
		return arrapi.Cover{}, false, err
	}
	return arr.Poster(ctx, c.server.Ask(ctx), movieID)
}

// RescanMovie asks Radarr to look at the files of a movie again. It is sent once, and
// no error means queued: Radarr also takes the id of a movie it does not have.
func (c *Client) RescanMovie(ctx context.Context, movieID int) error {
	return arr.Rescan(ctx, c.server, "RescanMovie", "movieId", movieID)
}

// MovieReleases searches every indexer of Radarr for a movie and gives what they
// offer, the best first. It is sent once, since each search counts at the indexers,
// and can take minutes: use a Client whose http.Client gives it the time.
func (c *Client) MovieReleases(ctx context.Context, movieID int) ([]Release, error) {
	if err := arr.CheckID("movie id", movieID); err != nil {
		return nil, err
	}
	r := rest.Request{Route: "/release", Query: ofMovie(movieID), Once: true}
	return arr.List(ctx, c.server.AskAfresh(ctx), r, (*releaseRow).release)
}

// Grab asks Radarr to download a release of a search it ran in the last 30 minutes,
// by the release's GUID and IndexerID. It is sent once. A refusal is a
// *[arrapi.GrabError] and nothing was grabbed; the same holds for [rest.ErrNotSent].
// After any other error the release may have been grabbed.
func (c *Client) Grab(ctx context.Context, guid string, indexerID int) error {
	return arr.Grab(ctx, c.server, guid, indexerID)
}

func ofMovie(id int) url.Values { return url.Values{"movieId": {strconv.Itoa(id)}} }
