package radarr

import (
	"context"
	"errors"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestAMovieIDBelowOneSendsNothing(t *testing.T) {
	for name, call := range map[string]func(context.Context, *Client, int) error{
		"MovieByID":       func(ctx context.Context, c *Client, id int) error { _, _, err := c.MovieByID(ctx, id); return err },
		"HistoryForMovie": func(ctx context.Context, c *Client, id int) error { _, err := c.HistoryForMovie(ctx, id); return err },
		"RescanMovie":     func(ctx context.Context, c *Client, id int) error { return c.RescanMovie(ctx, id) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, id := range []int{0, -1} {
				f := newFake().radarr(vRadarr)
				if err := call(t.Context(), newClient(t, f), id); !errors.Is(err, errMovieID) {
					t.Errorf("%s(%d) = %v, want %v", name, id, err, errMovieID)
				}
				if got := f.requests(); len(got) != 0 {
					t.Errorf("%s(%d) sent %q", name, id, got)
				}
			}
			f := newFake().radarr(vRadarr)
			if err := call(t.Context(), newClient(t, f), 1); errors.Is(err, errMovieID) || len(f.requests()) == 0 {
				t.Errorf("%s(1) = %v after %q, want the first id asked for", name, err, f.requests())
			}
		})
	}
}

func TestAMovieWithoutItsIDIsADecodeError(t *testing.T) {
	f := newFake().radarr(vRadarr)
	f.on("GET /api/v3/movie", ans(200, vRadarr, `[{"id":4,"title":"A"},{"title":"B"}]`))
	f.on("GET /api/v3/movie/7", ans(200, vRadarr, `{"title":"B"}`))
	c := newClient(t, f)
	_, err := c.Movies(t.Context())
	if _, ok := errors.AsType[*arrapi.DecodeError](err); !ok || err.Error() != "arrapi: decode /api/v3/movie: list item 1 has no id of 1 or more" {
		t.Errorf("Movies = %v, want a *arrapi.DecodeError that names the place in the list", err)
	}
	_, _, err = c.MovieByID(t.Context(), 7)
	if _, ok := errors.AsType[*arrapi.DecodeError](err); !ok || err.Error() != "arrapi: decode /api/v3/movie/7: the answer has no id of 1 or more" {
		t.Errorf("MovieByID = %v, want a *arrapi.DecodeError that names the missing id", err)
	}
}
