package radarr

import (
	"context"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// RescanMovie asks the server to rescan the movie's files. It runs a fresh detection,
// then sends the command at most once and never through a redirect. A failure the
// attempt cannot settle wraps arrapi.ErrCommandOutcomeUnknown, since the server may
// have run the command; one whose request never left the client wraps
// arrapi.ErrCommandNotSent.
func (c *Client) RescanMovie(ctx context.Context, movieID int) error {
	if movieID < 1 {
		return errMovieID
	}
	return c.s.Mutate(ctx, func(ctx context.Context, d *transport.Detection, e radarrAPIv3) transport.Result {
		return e.rescan(ctx, d, movieID)
	})
}
