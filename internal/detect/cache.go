package detect

import (
	"context"
	"sync"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// cache shares detection runs among concurrent callers, lazy and forced. A void run
// keeps a link to its replacement, whose outcome stays readable for the void run's
// waiters; the installed detection lives in the client's State, until an answer
// contradicts it.
type cache struct {
	t      *transport.Client
	flight *flight // the listed run; guarded by mu, never held across I/O
	app    string
	mu     sync.Mutex
}

// flight is one run on its leader's goroutine; its results are written before done
// closes.
type flight struct {
	det      *transport.Detection
	err      error
	done     chan struct{}
	next     *flight // guarded by cache.mu
	through  uint64  // walkArms' through
	canceled bool    // the leader's context had ended, or left no time for its next attempt
	returned bool    // the run returned rather than panicked
}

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

// acquire returns the first outcome that applies to the caller. It joins at most
// maxJoins runs, then leads one, whose outcome is its own.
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

type claimed struct {
	det  *transport.Detection
	f    *flight
	err  error
	at   uint64 // the epoch the join read
	lead bool
}

// claim is one claim, decided under mu: an ended context takes nothing; a lazy caller
// takes the installed detection; while join allows, the caller joins prev's
// replacement, else the listed run, else leads a new listed run, and the run it joins
// or leads becomes prev's replacement; after that it leads a run of its own, listed
// only into an empty slot.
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

// void reports whether f's outcome tells nothing to a waiter whose claim read epoch at.
func (f *flight) void(at uint64) bool {
	return !f.returned || f.through < at || f.err != nil && f.canceled
}

// lead tries to install a success before it clears the slot, so a lazy claim that
// finds the slot empty takes what Install kept instead of running again. A run that
// panics in a caller's transport, proxy, observer or logger still ends f, void, and
// the panic goes on to the leader.
func (c *cache) lead(ctx context.Context, f *flight) (*transport.Detection, error) {
	defer func() {
		c.mu.Lock()
		if c.flight == f {
			c.flight = nil
		}
		c.mu.Unlock()
		close(f.done)
	}()
	d, through, late, err := walkArms(ctx, c.t, c.app, false)
	if err == nil {
		c.t.Install(d)
	}
	f.det, f.err, f.through = d, err, through
	f.canceled = late || ctx.Err() != nil
	f.returned = true
	return d, err
}

// fresh runs a detection of its own, not shared, and installs it; once gives each
// probe one attempt.
func (c *cache) fresh(ctx context.Context, once bool) (*transport.Detection, error) {
	d, _, _, err := walkArms(ctx, c.t, c.app, once)
	if err == nil {
		c.t.Install(d)
	}
	return d, err
}
