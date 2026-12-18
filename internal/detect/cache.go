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

// run leads or joins the one in-flight lazy run, whatever is installed, and installs
// its detection.
func (c *cache) run(ctx context.Context) (*transport.Detection, error) {
	d, _, err := c.join(ctx, false)
	return d, err
}

// join is run for get when lazy: with no run in flight, a lazy caller takes the
// detection installed since its own check instead of leading. A waiter whose
// leader's context ended, or whose run was doomed when it joined, leads or joins
// the next run once, never a run beside it; that next run's outcome is final.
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
		// A run anchored before the epoch the waiter read could not pass its end
		// check, since the epoch only grows: its failure says nothing about the
		// server the waiter asked about.
		doomed := f.anchored && f.anchor < joined
		if f.err == nil || !again || (!f.canceled && !doomed) {
			return f.det, true, f.err
		}
	}
}

// claim decides under mu, which a leader takes only after it installs: the
// installed detection for a lazy caller when no run is in flight, else the run
// in flight and the epoch the caller joins it at, else a new run it leads.
func (c *cache) claim(lazy bool) (cur *transport.Detection, f *flight, joined uint64, lead bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flight != nil {
		return nil, c.flight, c.t.State().Epoch, false
	}
	if cur = c.t.Current(); lazy && cur != nil {
		return cur, nil, 0, false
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
