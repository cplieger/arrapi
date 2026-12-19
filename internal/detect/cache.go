package detect

import (
	"context"
	"sync"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// cache shares one lazy detection run among concurrent callers. It stores no result:
// the client's State holds the installed detection, which lasts until an answer
// contradicts it.
type cache struct {
	t      *transport.Client
	flight *flight // the one in-flight lazy run; guarded by mu, never held across I/O
	app    string
	mu     sync.Mutex
}

// flight is one lazy run, published to its waiters when done closes.
type flight struct {
	det      *transport.Detection
	err      error
	done     chan struct{}
	anchor   uint64
	anchored bool
	canceled bool // the leader's context had ended
}

// newCache returns the single-flight cache of client t expecting app.
func newCache(t *transport.Client, app string) *cache { return &cache{t: t, app: app} }

// get returns the installed detection while it is current, else the detection of a
// run it led or joined, with ran true.
func (c *cache) get(ctx context.Context) (d *transport.Detection, ran bool, err error) {
	if cur := c.t.Current(); cur != nil {
		return cur, false, nil
	}
	return c.join(ctx, true)
}

// run leads or joins the one in-flight lazy run even with a detection installed.
func (c *cache) run(ctx context.Context) (*transport.Detection, error) {
	d, _, err := c.join(ctx, false)
	return d, err
}

// join leads or joins the lazy run. A waiter claims once more when the run it joined
// was stale at its join, or failed with its leader's context ended; a lazy one may
// then take a detection installed since. That second claim's outcome is final, but a
// success stale at that join is a *arrapi.ServerChangedError.
func (c *cache) join(ctx context.Context, lazy bool) (*transport.Detection, bool, error) {
	for again := true; ; again = false {
		cur, f, joined, lead := c.claim(lazy)
		switch {
		case cur != nil:
			return cur, false, nil
		case lead:
			d, err := c.lead(ctx, f)
			return d, true, err
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, true, ctx.Err()
		}
		if again && (f.stale(joined) || f.err != nil && f.canceled) {
			if err := ctx.Err(); err != nil {
				return nil, true, err
			}
			continue
		}
		d, err := c.outcome(f, joined)
		return d, true, err
	}
}

// stale reports whether f anchored before the epoch a waiter joined it at: such a run
// tells the waiter nothing about the server it asked about, since it failed, or passed
// its end check before the epoch moved.
func (f *flight) stale(joined uint64) bool { return f.anchored && f.anchor < joined }

// outcome is what a waiter's last claim, made at epoch joined, takes from f.
func (c *cache) outcome(f *flight, joined uint64) (*transport.Detection, error) {
	if f.err == nil && f.stale(joined) {
		return nil, c.t.ChangedError(c.t.State(), f.det.Identity.AppVersion)
	}
	return f.det, f.err
}

// claim returns, under mu, the run in flight and the epoch the caller joins it at,
// else for a lazy caller the installed detection, else a new run it leads.
func (c *cache) claim(lazy bool) (cur *transport.Detection, f *flight, joined uint64, lead bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flight != nil {
		return nil, c.flight, c.t.State().Epoch, false
	}
	if lazy {
		// lead tries its Install before it takes mu to clear its flight.
		if d := c.t.Current(); d != nil {
			return d, nil, 0, false
		}
	}
	c.flight = &flight{done: make(chan struct{})}
	return nil, c.flight, 0, true
}

func (c *cache) lead(ctx context.Context, f *flight) (*transport.Detection, error) {
	r := transport.NewProbeRun()
	d, err := walkArms(ctx, c.t, r, c.app, false)
	if err == nil {
		c.t.Install(d)
	}
	f.det, f.err = d, err
	f.anchor, f.anchored = r.Anchor()
	f.canceled = ctx.Err() != nil
	c.mu.Lock()
	c.flight = nil
	c.mu.Unlock()
	close(f.done)
	return d, err
}

// fresh runs a detection of its own, not shared, and installs it; once gives each
// probe one attempt.
func (c *cache) fresh(ctx context.Context, once bool) (*transport.Detection, error) {
	d, err := walkArms(ctx, c.t, transport.NewProbeRun(), c.app, once)
	if err == nil {
		c.t.Install(d)
	}
	return d, err
}
