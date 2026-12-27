package sonarr

import (
	"context"
	"errors"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestASeriesIDBelowOneSendsNothing(t *testing.T) {
	for name, call := range map[string]func(context.Context, *Client, int) error{
		"SeriesByID":        func(ctx context.Context, c *Client, id int) error { _, _, err := c.SeriesByID(ctx, id); return err },
		"Episodes":          func(ctx context.Context, c *Client, id int) error { _, err := c.Episodes(ctx, id); return err },
		"EpisodesWithFiles": func(ctx context.Context, c *Client, id int) error { _, err := c.EpisodesWithFiles(ctx, id); return err },
		"EpisodeFiles":      func(ctx context.Context, c *Client, id int) error { _, err := c.EpisodeFiles(ctx, id); return err },
		"HistoryForSeries":  func(ctx context.Context, c *Client, id int) error { _, err := c.HistoryForSeries(ctx, id); return err },
		"RescanSeries":      func(ctx context.Context, c *Client, id int) error { return c.RescanSeries(ctx, id) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, id := range []int{0, -1} {
				f := newFake().sonarr4(v4)
				if err := call(t.Context(), newClient(t, f), id); !errors.Is(err, errSeriesID) {
					t.Errorf("%s(%d) = %v, want %v", name, id, err, errSeriesID)
				}
				if got := f.requests(); len(got) != 0 {
					t.Errorf("%s(%d) sent %q", name, id, got)
				}
			}
		})
	}
}

func TestAResourceWithoutItsIDIsADecodeError(t *testing.T) {
	const base = "/api/v3"
	for path, call := range map[string]func(context.Context, *Client) error{
		"/series":         func(ctx context.Context, c *Client) error { _, err := c.Series(ctx); return err },
		"/episode":        func(ctx context.Context, c *Client) error { _, err := c.Episodes(ctx, 1); return err },
		"/episodefile":    func(ctx context.Context, c *Client) error { _, err := c.EpisodeFiles(ctx, 1); return err },
		"/history/series": func(ctx context.Context, c *Client) error { _, err := c.HistoryForSeries(ctx, 1); return err },
		"/tag":            func(ctx context.Context, c *Client) error { _, err := c.Tags(ctx); return err },
		"/command":        func(ctx context.Context, c *Client) error { _, err := c.Commands(ctx); return err },
	} {
		t.Run(path, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			f.on("GET "+base+path, ans(200, v4, `[{"id":4},{"id":0}]`))
			err := call(t.Context(), newClient(t, f))
			if _, ok := errors.AsType[*arrapi.DecodeError](err); !ok {
				t.Fatalf("error = %v, want a *arrapi.DecodeError", err)
			}
			if want := "arrapi: decode " + base + path + ": list item 1 has no id of 1 or more"; err.Error() != want {
				t.Errorf("Error() = %q, want %q", err, want)
			}
		})
	}
}
