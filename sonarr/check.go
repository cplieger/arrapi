package sonarr

import (
	"context"

	"github.com/cplieger/arrapi/v4/internal/detect"
	"github.com/cplieger/go/masked"
)

// Check tests a connection a setup form has not saved: it validates baseURL and key as
// New does, runs the fresh detection Info runs (one attempt per request, at most 5 s
// in all) and reports what it found. A failure is an *arrapi.CheckError naming what
// to fix, unless ctx has ended when Check fails: then it returns ctx.Err(), even for
// a baseURL or key New refuses. It keeps no client. WithHTTPClient, WithProxy,
// WithLogger, WithLoggedErrorText and WithObserver apply as in New; WithMaxAttempts,
// WithBaseDelay and WithTimeout have no effect. A non-nil WithProxy beside
// WithHTTPClient returns New's refusal itself, not a *arrapi.CheckError, because the
// caller's code is at fault, not the connection.
func Check(ctx context.Context, baseURL string, key masked.Secret, opts ...Option) (Info, error) {
	var o options
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		opt(&o)
	}
	c, err := New(baseURL, key, opts...)
	if err != nil {
		return Info{}, detect.CheckFailure(ctx, err)
	}
	// Close also drops the idle connections of a caller's transport.
	if o.cfg.HTTPClient == nil {
		defer c.Close()
	}
	d, err := c.s.Check(ctx)
	if err != nil {
		return Info{}, err
	}
	return c.info(d), nil
}
