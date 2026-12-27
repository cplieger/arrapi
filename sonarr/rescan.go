package sonarr

import (
	"context"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// RescanSeries asks the server to rescan the series' files. It runs a fresh detection,
// then sends the command at most once and never through a redirect. A failure the
// attempt cannot settle wraps arrapi.ErrCommandOutcomeUnknown, since the server may
// have run the command; one whose request never left the client wraps
// arrapi.ErrCommandNotSent.
func (c *Client) RescanSeries(ctx context.Context, seriesID int) error {
	if seriesID < 1 {
		return errSeriesID
	}
	return c.s.Mutate(ctx, func(ctx context.Context, d *transport.Detection, e engine) transport.Result {
		return e.rescan(ctx, d, seriesID)
	})
}
