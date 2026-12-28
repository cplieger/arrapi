package radarr

import (
	"context"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

// Info is what a detection found.
type Info struct {
	Version string     // system/status "version", e.g. "6.4.4.10685", single-line, at most 64 bytes
	API     arrapi.API // APIv3: Radarr (API v3)
	// InstanceName is system/status "instanceName", presented like Version: a display
	// label the user sets, "Radarr" unless renamed. It is not unique and a rename
	// changes it, so it never identifies a server.
	InstanceName string
	Deprecated   bool // the server lists API v3 in /api "deprecated"
}

// Info runs a fresh detection, one attempt per probe, until ctx's deadline or for 5 s without one, and
// reports what it found. Later calls use that detection, or an equal one already
// installed, while it remains current.
func (c *Client) Info(ctx context.Context) (Info, error) {
	d, err := c.s.Info(ctx)
	if err != nil {
		return Info{}, err
	}
	return info(d), nil
}

func info(d *transport.Detection) Info {
	return Info{Version: d.Version, API: d.API, Deprecated: d.Deprecated, InstanceName: d.InstanceName}
}
