package detect

import (
	"context"
	"sync"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// cache shares lazy detection runs among concurrent callers. It stores no result:
// the client's State holds the installed detection, which lasts until an answer
// contradicts it.
type cache struct {
	t      *transport.Client
	flight *flight // the listed run new claims join; guarded by mu, never held across I/O
	app    string
	mu     sync.Mutex
}

// flight is one run on its leader's goroutine, published to its waiters when done
// closes.
type flight struct {
	det      *transport.Detection
	err      error
	done     chan struct{}
	next     *flight // the run this one's re-claiming waiters share; guarded by cache.mu
	through  uint64  // the last epoch the outcome holds for (walkArms)
	canceled bool    // the leader's context had ended
}

// maxJoins is how many runs one acquisition joins before it leads its own.
const maxJoins = 2

// newCache returns the single-flight cache of client t expecting app.
func newCache(t *transport.Client, app string) *cache { return &cache{t: t, app: app} }

// get returns the installed detection while it is current, else the detection of a
// run it led or joined, with ran true.
func (c *cache) get(ctx context.Context) (d *transport.Detection, ran bool, err error) {
	return c.acquire(ctx, true)
}

// run leads or joins a run even with a detection installed.
func (c *cache) run(ctx context.Context) (*transport.Detection, error) {
	d, _, err := c.acquire(ctx, false)
	return d, err
}

// acquire claims until an outcome applies to the caller; a run void for it sends it
// to its next claim. It joins at most maxJoins runs, then leads one, and a run it
// leads is its outcome.
func (c *cache) acquire(ctx context.Context, lazy bool) (*transport.Detection, bool, error) {
	var prev *flight
	for joins := 0; ; joins++ {
		cl := c.claim(ctx, lazy, prev, joins < maxJoins)
		switch {
		case cl.err != nil:
			return nil, true, cl.err
		case cl.det != nil:
			return cl.det, false, nil
		case cl.lead:
			d, err := c.lead(ctx, cl.f)
			return d, true, err
		}
		select {
		case <-cl.f.done:
		case <-ctx.Done():
			return nil, true, ctx.Err()
		}
		if !cl.f.void(cl.at) {
			return cl.f.det, true, cl.f.err
		}
		prev = cl.f
	}
}

// claimed is one claim's decision.
type claimed struct {
	det  *transport.Detection // the installed detection, taken
	f    *flight              // the run joined, or led when lead
	err  error                // the caller's context had ended
	at   uint64               // the epoch the join read
	lead bool
}

// claim decides one claim under mu: nothing once the caller's context has ended; for
// a lazy caller the installed detection; while join allows, the run that replaced
// prev, else the listed run, else a new listed run; once join is spent, a new run,
// listed only into an empty slot. A run a re-claim joins or leads replaces prev.
func (c *cache) claim(ctx context.Context, lazy bool, prev *flight, join bool) claimed {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return claimed{err: err}
	}
	s := c.t.State()
	switch {
	case lazy && s.Det != nil:
		return claimed{det: s.Det}
	case join && prev != nil && prev.next != nil:
		return claimed{f: prev.next, at: s.Epoch}
	case join && c.flight != nil:
		if prev != nil {
			prev.next = c.flight
		}
		return claimed{f: c.flight, at: s.Epoch}
	}
	f := &flight{done: make(chan struct{})}
	if c.flight == nil {
		c.flight = f
	}
	if join && prev != nil {
		prev.next = f
	}
	return claimed{f: f, lead: true}
}

// void reports whether done run f tells a waiter whose claim read epoch at nothing:
// its outcome holds only through an earlier epoch, or it failed after its leader's
// context ended.
func (f *flight) void(at uint64) bool {
	return f.through < at || f.err != nil && f.canceled
}

// lead runs f on the leader's context. It installs a success before it clears the
// slot, so a claim that finds the slot empty sees what the run installed.
func (c *cache) lead(ctx context.Context, f *flight) (*transport.Detection, error) {
	d, through, err := walkArms(ctx, c.t, c.app, false)
	if err == nil {
		c.t.Install(d)
	}
	f.det, f.err, f.through = d, err, through
	f.canceled = ctx.Err() != nil
	c.mu.Lock()
	if c.flight == f {
		c.flight = nil
	}
	c.mu.Unlock()
	close(f.done)
	return d, err
}

// fresh runs a detection of its own, not shared, and installs it; once gives each
// probe one attempt.
func (c *cache) fresh(ctx context.Context, once bool) (*transport.Detection, error) {
	d, _, err := walkArms(ctx, c.t, c.app, once)
	if err == nil {
		c.t.Install(d)
	}
	return d, err
}
