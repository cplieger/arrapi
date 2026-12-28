package sonarr

import (
	"context"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

// Info is what a detection found.
type Info struct {
	Version string     // system/status "version", e.g. "5.0.0.2635", single-line, at most 64 bytes
	API     arrapi.API // APIv3: Sonarr v4 (API v3); APIv5: Sonarr v5 (API v5)
	// InstanceName is system/status "instanceName", presented like Version: a display
	// label the user sets, "Sonarr" unless renamed. It is not unique and a rename
	// changes it, so it never identifies a server.
	InstanceName string
	Deprecated   bool // the server lists API in /api "deprecated"
	Features     Features
}

// Info runs a fresh detection, one attempt per probe, until ctx's deadline or for 5 s without one, and
// reports what it found. Later calls use that detection, or an equal one already
// installed, while it remains current.
func (c *Client) Info(ctx context.Context) (Info, error) {
	d, err := c.s.Info(ctx)
	if err != nil {
		return Info{}, err
	}
	return c.info(d), nil
}

func (c *Client) info(d *transport.Detection) Info {
	return Info{Version: d.Version, API: d.API, Deprecated: d.Deprecated, Features: c.engine(d).features(), InstanceName: d.InstanceName}
}
