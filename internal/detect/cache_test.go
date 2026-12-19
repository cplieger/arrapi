package detect

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

func TestCacheNoExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		d, ran, err := cache.get(t.Context())
		if err != nil || !ran {
			t.Fatalf("first get = (ran %v, %v), want a run", ran, err)
		}
		f.clearLog()
		time.Sleep(24 * time.Hour)
		got, ran, err := cache.get(t.Context())
		if err != nil || ran || got != d {
			t.Errorf("get a day later = (%p, ran %v, %v), want the same detection without a run", got, ran, err)
		}
		wantRequests(t, f)
	})
}

func TestCacheSharesOneRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		hold, release := releaser(t)
		f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))))
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		var got [3]*transport.Detection
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() {
				d, ran, err := cache.get(t.Context())
				if err != nil || !ran {
					t.Errorf("get %d = (ran %v, %v)", i, ran, err)
				}
				got[i] = d
			})
		}
		synctest.Wait()
		release()
		wg.Wait()
		if got[0] == nil || got[0] != got[1] || got[1] != got[2] {
			t.Errorf("detections = %p %p %p, want one shared", got[0], got[1], got[2])
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
		if c.Current() != got[0] {
			t.Error("the shared run's detection is not installed")
		}
	})
}

func TestCacheLazyJoinReusesInstalledDetection(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	cache := newCache(c, arrapi.AppSonarr)
	d, err := cache.fresh(t.Context(), false)
	if err != nil {
		t.Fatalf("fresh: %v", err)
	}
	f.clearLog()
	got, ran, err := cache.acquire(t.Context(), true)
	if err != nil || ran || got != d {
		t.Errorf("lazy acquire = (%p, ran %v, %v), want the installed %p without a run", got, ran, err, d)
	}
	wantRequests(t, f)
}

func TestCacheCancelledWaiterReturnsItsOwnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		hold, release := releaser(t)
		f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))))
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		leader := make(chan error, 1)
		go func() { _, err := cache.run(t.Context()); leader <- err }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		waiter := make(chan error, 1)
		go func() { _, err := cache.run(ctx); waiter <- err }()
		synctest.Wait()
		cancel()
		if err := <-waiter; !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled waiter = %v, want context.Canceled", err)
		}
		release()
		if err := <-leader; err != nil {
			t.Errorf("leader = %v, want its detection", err)
		}
	})
}

func TestCacheFailedRunInstallsNothing(t *testing.T) {
	f := newFake()
	serveRadarr(f, vR)
	c := newClient(t, f, transport.Config{})
	cache := newCache(c, arrapi.AppSonarr)
	if _, _, err := cache.get(t.Context()); err == nil {
		t.Fatal("get against Radarr succeeded")
	}
	if c.Current() != nil {
		t.Error("a failed run installed a detection")
	}
	if _, err := cache.fresh(t.Context(), false); err == nil {
		t.Fatal("fresh against Radarr succeeded")
	}
	if c.Current() != nil {
		t.Error("a failed fresh installed a detection")
	}
}

// TestConcurrentGetAndFreshSameServerBothUsable runs a lazy detection and a rescan's
// fresh one against one Sonarr 4.0 at once: both anchor in the same epoch, so both
// pass the end check although the first install replaced the State pointer.
func TestConcurrentGetAndFreshSameServerBothUsable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		hold, release := releaser(t)
		f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))))
		c := newClient(t, f, transport.Config{})
		s := newSession(c)
		readErr, rescanErr := make(chan error, 1), make(chan error, 1)
		var out []any
		go func() { readErr <- s.Read(t.Context(), readSeries(&out)) }()
		go func() { rescanErr <- s.Mutate(t.Context(), rescan) }()
		synctest.Wait()
		release()
		if err := <-readErr; err != nil {
			t.Errorf("Read = %v", err)
		}
		if err := <-rescanErr; err != nil {
			t.Errorf("RescanSeries = %v", err)
		}
		posts := 0
		for _, r := range f.requests() {
			if r == "POST /api/v3/command" {
				posts++
			}
		}
		if posts != 1 {
			t.Errorf("POST sent %d times, want once: %q", posts, f.requests())
		}
	})
}

func TestLeaderCancelDoesNotSurface(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		hold, release := releaser(t)
		f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))),
			ans(200, v4, statusBody("Sonarr", v4)))
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		ctx, cancel := context.WithCancel(t.Context())
		leader := make(chan error, 1)
		go func() { _, err := cache.run(ctx); leader <- err }()
		synctest.Wait()
		waiter := make(chan *transport.Detection, 1)
		go func() {
			d, err := cache.run(t.Context())
			if err != nil {
				t.Errorf("waiter = %v, want a detection of its own run", err)
			}
			waiter <- d
		}()
		synctest.Wait()
		cancel()
		if err := <-leader; !errors.Is(err, context.Canceled) {
			t.Errorf("leader = %v, want its own context.Canceled", err)
		}
		release()
		if d := <-waiter; d == nil || c.Current() != d {
			t.Errorf("waiter's detection %p is not the installed %p", d, c.Current())
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api", "GET /api/v3/system/status")
	})
}

// TestJoinAfterDoomLeadsNextRun: a lazy run R1 anchors at epoch e; a read on a
// detection fresh installed at e gets a header-less 503, whose mark dooms R1; the
// read waits for R1 to end and then leads the next run, while R1's leader and a
// waiter that joined before the 503 get R1's error.
func TestJoinAfterDoomLeadsNextRun(t *testing.T) {
	setup := func(t *testing.T) (*fakeServer, *transport.Client, *Session[engine], *transport.Detection) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		s := newSession(c)
		d, err := s.cache.fresh(t.Context(), false)
		if err != nil {
			t.Fatalf("fresh: %v", err)
		}
		f.clearLog()
		return f, c, s, d
	}
	retryAfter503 := func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return nil
	}
	t.Run("a doomed run", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, c, s, _ := setup(t)
			r1Status, releaseR1 := releaser(t)
			leaderDone := make(chan struct{})
			f.on("GET /api/v3/system/status",
				held(r1Status, ans(200, v4, statusBody("Sonarr", v4))),
				func(w http.ResponseWriter, r *http.Request) error {
					<-leaderDone
					return ans(200, v4, statusBody("Sonarr", v4))(w, r)
				})
			f.on("GET "+series, retryAfter503, ans(200, v4, `[{"id":1}]`))
			var leaderErr, waiterErr error
			go func() { _, leaderErr = s.cache.run(t.Context()); close(leaderDone) }()
			synctest.Wait()
			waiterDone := make(chan struct{})
			go func() { _, waiterErr = s.cache.run(t.Context()); close(waiterDone) }()
			synctest.Wait()
			readDone := make(chan error, 1)
			var out []any
			go func() { readDone <- s.Read(t.Context(), readSeries(&out)) }()
			synctest.Wait()
			time.Sleep(time.Second)
			synctest.Wait()
			releaseR1()
			<-leaderDone
			<-waiterDone
			for who, err := range map[string]error{"leader": leaderErr, "earlier waiter": waiterErr} {
				e, ok := errors.AsType[*arrapi.ServerChangedError](err)
				if !ok || e.To != "" {
					t.Errorf("%s = %v, want R1's ServerChangedError with To \"\"", who, err)
				}
			}
			if err := <-readDone; err != nil {
				t.Fatalf("Read = %v, want the next run's data", err)
			}
			if len(out) != 1 {
				t.Errorf("Read decoded %v", out)
			}
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET "+series,
				"GET /api", "GET /api/v3/system/status", "GET "+series)
			if c.Current() == nil {
				t.Error("the next run installed nothing")
			}
		})
	})
	t.Run("a run that anchors after the mark is shared", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, _, s, _ := setup(t)
			r1API, releaseR1 := releaser(t)
			f.on("GET /api", held(r1API, ans(200, v4, apiBodyNoDeprecated("v3"))))
			f.on("GET "+series, retryAfter503, ans(200, v4, `[{"id":1}]`))
			var leaderErr, waiterErr error
			leaderDone, waiterDone := make(chan struct{}), make(chan struct{})
			go func() { _, leaderErr = s.cache.run(t.Context()); close(leaderDone) }()
			synctest.Wait()
			go func() { _, waiterErr = s.cache.run(t.Context()); close(waiterDone) }()
			synctest.Wait()
			readDone := make(chan error, 1)
			var out []any
			go func() { readDone <- s.Read(t.Context(), readSeries(&out)) }()
			synctest.Wait()
			time.Sleep(time.Second)
			synctest.Wait()
			releaseR1()
			<-leaderDone
			<-waiterDone
			if leaderErr != nil || waiterErr != nil {
				t.Errorf("leader = %v, waiter = %v, want R1's detection", leaderErr, waiterErr)
			}
			if err := <-readDone; err != nil {
				t.Fatalf("Read = %v", err)
			}
			wantRequests(t, f, "GET /api", "GET "+series, "GET /api/v3/system/status", "GET "+series)
		})
	})
}

// TestCacheWaiterTakesASuccessItsLeaderOutlived: the leader's context ends after
// its run's last answer arrived, so the run succeeds; a waiter takes that detection
// and sends nothing of its own.
func TestCacheWaiterTakesASuccessItsLeaderOutlived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		hold, release := releaser(t)
		ctx, cancel := context.WithCancel(t.Context())
		f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))))
		f.beforeDecode("GET /api/v3/system/status", cancel)
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		type outcome struct {
			d   *transport.Detection
			err error
		}
		leader, waiter := make(chan outcome, 1), make(chan outcome, 1)
		go func() { d, err := cache.run(ctx); leader <- outcome{d, err} }()
		synctest.Wait()
		go func() { d, err := cache.run(t.Context()); waiter <- outcome{d, err} }()
		synctest.Wait()
		release()
		l, w := <-leader, <-waiter
		if l.err != nil || ctx.Err() == nil {
			t.Fatalf("leader = %v with its context's error %v, want a success outliving its context", l.err, ctx.Err())
		}
		if w.err != nil || w.d != l.d {
			t.Errorf("waiter = (%p, %v), want the leader's detection %p", w.d, w.err, l.d)
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
	})
}

func TestCacheWaiterRerunsASuccessStaleWhenItJoined(t *testing.T) {
	type outcome struct {
		d   *transport.Detection
		err error
	}
	setup := func(t *testing.T) (*fakeServer, *transport.Client, *Session[engine], chan<- struct{}, chan outcome) {
		f := newFake()
		serveSonarr4(f, v4)
		passed, release := make(chan struct{}), make(chan struct{})
		c := newClient(t, f, transport.Config{Logger: slog.New(&onDetected{reached: passed, release: release})})
		s := newSession(c)
		leader := make(chan outcome, 1)
		go func() { d, err := s.cache.run(t.Context()); leader <- outcome{d, err} }()
		<-passed
		return f, c, s, release, leader
	}
	t.Run("a run", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, c, s, release, leader := setup(t)
			c.MarkUnknown(series, c.State().Epoch)
			waiter := make(chan outcome, 1)
			go func() { d, err := s.cache.run(t.Context()); waiter <- outcome{d, err} }()
			synctest.Wait()
			close(release)
			l, w := <-leader, <-waiter
			if l.err != nil {
				t.Fatalf("leader = %v, want its run's detection", l.err)
			}
			if w.err != nil || w.d == l.d || c.Current() != w.d {
				t.Errorf("waiter = (%p, %v), want a detection of its own run, installed (Current %p), not the leader's %p",
					w.d, w.err, c.Current(), l.d)
			}
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api", "GET /api/v3/system/status")
		})
	})
	t.Run("a lazy read after the server became Sonarr 5", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, c, s, release, leader := setup(t)
			serveSonarr5(f, v5)
			c.MarkUnknown(series, c.State().Epoch)
			read := make(chan error, 1)
			var out []any
			go func() { read <- s.Read(t.Context(), readSeries(&out)) }()
			synctest.Wait()
			close(release)
			<-leader
			if err := <-read; err != nil || out == nil {
				t.Fatalf("Read = %v with %v, want the v5 series", err, out)
			}
			if d := c.Current(); d == nil || d.API != arrapi.APIv5 {
				t.Errorf("installed detection = %+v, want API v5", d)
			}
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api", "GET /api/v5/system/status", "GET /api/v5/series")
		})
	})
	t.Run("Current", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, c, s, release, leader := setup(t)
			c.MarkUnknown(series, c.State().Epoch)
			current := make(chan outcome, 1)
			go func() { d, _, err := s.Current(t.Context()); current <- outcome{d, err} }()
			synctest.Wait()
			close(release)
			l, got := <-leader, <-current
			if got.err != nil || got.d == nil || got.d == l.d || c.Current() != got.d {
				t.Errorf("Current = (%p, %v), want a detection of its own run, installed (Current %p), not the leader's %p",
					got.d, got.err, c.Current(), l.d)
			}
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api", "GET /api/v3/system/status")
		})
	})
}

// onDetected holds the first "arrapi: detected" record until release closes: a run
// writes it after its end check and before its leader's Install.
type onDetected struct {
	reached chan<- struct{}
	release <-chan struct{}
	once    sync.Once
}

func (*onDetected) Enabled(context.Context, slog.Level) bool { return true }
func (h *onDetected) Handle(_ context.Context, rec slog.Record) error {
	if rec.Message == "arrapi: detected" {
		h.once.Do(func() {
			close(h.reached)
			<-h.release
		})
	}
	return nil
}
func (h *onDetected) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *onDetected) WithGroup(string) slog.Handler      { return h }

func newFlight() *flight { return &flight{done: make(chan struct{})} }

func setFlight(c *cache, f *flight) {
	c.mu.Lock()
	c.flight = f
	c.mu.Unlock()
}

// staleSuccess gives f a success that holds only through epoch e.
func staleSuccess(f *flight, e uint64) {
	f.det = &transport.Detection{Identity: transport.Identity{App: arrapi.AppSonarr, AppVersion: v4}, Epoch: e}
	f.through = e
}

// canceledFailure gives f a failure that holds through epoch e, its leader's context ended.
func canceledFailure(f *flight, e uint64) {
	f.err, f.canceled, f.through = context.Canceled, true, e
}

type cacheOutcome struct {
	d   *transport.Detection
	err error
}

func goRun(ctx context.Context, c *cache) <-chan cacheOutcome {
	out := make(chan cacheOutcome, 1)
	go func() { d, err := c.run(ctx); out <- cacheOutcome{d, err} }()
	return out
}

func TestCacheAcquireJoinsTwoRunsThenLeads(t *testing.T) {
	for name, void := range map[string]func(f *flight, at uint64){
		"leaders whose contexts ended": canceledFailure,
		"runs stale at the join":       func(f *flight, at uint64) { staleSuccess(f, at-1) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFake()
				serveSonarr4(f, v4)
				c := newClient(t, f, transport.Config{})
				cache := newCache(c, arrapi.AppSonarr)
				at, _ := c.MarkUnknown(series, c.State().Epoch)
				first, second, third := newFlight(), newFlight(), newFlight()
				setFlight(cache, first)
				waiter := goRun(t.Context(), cache)
				synctest.Wait()
				void(first, at)
				setFlight(cache, second)
				close(first.done)
				synctest.Wait()
				void(second, at)
				setFlight(cache, third)
				close(second.done)
				w := <-waiter
				if w.err != nil || w.d == nil || c.Current() != w.d {
					t.Fatalf("waiter = (%p, %v), want a detection of its own run, installed (Current %p)", w.d, w.err, c.Current())
				}
				wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
				later := goRun(t.Context(), cache)
				synctest.Wait()
				third.det, third.through = w.d, w.d.Epoch
				close(third.done)
				if l := <-later; l.err != nil || l.d != w.d {
					t.Errorf("a call after the waiter's own run = (%p, %v), want the listed run's %p", l.d, l.err, w.d)
				}
				wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
			})
		})
	}
}

// lockProbe is an ended context whose Err records whether mu was free when it was read.
type lockProbe struct {
	context.Context
	mu       *sync.Mutex
	unlocked bool
}

func (p *lockProbe) Err() error {
	if p.mu.TryLock() {
		p.mu.Unlock()
		p.unlocked = true
	}
	return context.Canceled
}

func TestCacheClaimRefusesAnEndedCaller(t *testing.T) {
	for _, tc := range []struct {
		name   string
		listed bool
		lazy   bool
	}{
		{"an empty slot", false, false},
		{"a listed run", true, false},
		{"an installed detection", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			serveSonarr4(f, v4)
			c := newClient(t, f, transport.Config{})
			cache := newCache(c, arrapi.AppSonarr)
			if tc.lazy {
				if _, err := cache.fresh(t.Context(), false); err != nil {
					t.Fatalf("fresh: %v", err)
				}
			}
			var listed *flight
			if tc.listed {
				listed = newFlight()
				setFlight(cache, listed)
			}
			prev := newFlight()
			ctx := &lockProbe{Context: t.Context(), mu: &cache.mu}
			cl := cache.claim(ctx, tc.lazy, prev, true)
			if !errors.Is(cl.err, context.Canceled) || cl.f != nil || cl.det != nil {
				t.Errorf("claim = %+v, want only the context's error", cl)
			}
			if cache.flight != listed || prev.next != nil {
				t.Errorf("listed %p, replacement %p; want %p and none", cache.flight, prev.next, listed)
			}
			if ctx.unlocked {
				t.Error("claim read the context's error outside mu")
			}
		})
	}
}

func TestCacheLazyReclaimTakesTheInstalledDetection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		at, _ := c.MarkUnknown(series, c.State().Epoch)
		stale, listed := newFlight(), newFlight()
		setFlight(cache, stale)
		type got struct {
			d   *transport.Detection
			ran bool
			err error
		}
		waiter := make(chan got, 1)
		go func() { d, ran, err := cache.get(t.Context()); waiter <- got{d, ran, err} }()
		synctest.Wait()
		installed, err := cache.fresh(t.Context(), false)
		if err != nil {
			t.Fatalf("fresh: %v", err)
		}
		staleSuccess(stale, at-1)
		setFlight(cache, listed)
		close(stale.done)
		synctest.Wait()
		select {
		case w := <-waiter:
			if w.err != nil || w.ran || w.d != installed {
				t.Errorf("get = (%p, ran %v, %v), want the installed %p with ran false", w.d, w.ran, w.err, installed)
			}
		default:
			t.Error("the lazy waiter joined the listed run over the installed detection")
			close(listed.done)
			<-waiter
		}
	})
}

func TestCacheForcedReclaimLeadsPastAnInstalledDetection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		cache := newCache(c, arrapi.AppSonarr)
		at, _ := c.MarkUnknown(series, c.State().Epoch)
		stale := newFlight()
		setFlight(cache, stale)
		waiter := goRun(t.Context(), cache)
		synctest.Wait()
		installed, err := cache.fresh(t.Context(), false)
		if err != nil {
			t.Fatalf("fresh: %v", err)
		}
		staleSuccess(stale, at-1)
		setFlight(cache, nil)
		close(stale.done)
		if w := <-waiter; w.err != nil || w.d == nil || w.d == installed {
			t.Errorf("run = (%p, %v), want a detection of its own run, not the installed %p", w.d, w.err, installed)
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api", "GET /api/v3/system/status")
	})
}

func TestCacheVoidRunsWaitersShareItsReplacement(t *testing.T) {
	t.Run("a replacement in flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFake()
			serveSonarr4(f, v4)
			hold, release := releaser(t)
			f.on("GET /api/v3/system/status", held(hold, ans(200, v4, statusBody("Sonarr", v4))))
			c := newClient(t, f, transport.Config{})
			cache := newCache(c, arrapi.AppSonarr)
			at, _ := c.MarkUnknown(series, c.State().Epoch)
			stale := newFlight()
			setFlight(cache, stale)
			one, two := goRun(t.Context(), cache), goRun(t.Context(), cache)
			synctest.Wait()
			staleSuccess(stale, at-1)
			setFlight(cache, nil)
			close(stale.done)
			synctest.Wait()
			release()
			a, b := <-one, <-two
			if a.err != nil || b.err != nil || a.d == nil || a.d != b.d {
				t.Errorf("waiters = (%p, %v) and (%p, %v), want one shared detection", a.d, a.err, b.d, b.err)
			}
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
		})
	})
	errReplaced := errors.New("the replacement failed")
	for _, tc := range []struct {
		name string
		mark bool // the replacement's own mark stored the epoch its failure holds through
		move bool // another answer moved the epoch after the replacement ended
	}{
		{"a done replacement's failure", false, false},
		{"a done replacement's failure, its own mark since", true, false},
		{"a done replacement's failure, another answer since", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFake()
				serveSonarr4(f, v4)
				c := newClient(t, f, transport.Config{})
				cache := newCache(c, arrapi.AppSonarr)
				at, _ := c.MarkUnknown(series, c.State().Epoch)
				stale, replacement := newFlight(), newFlight()
				setFlight(cache, stale)
				late := goRun(t.Context(), cache)
				synctest.Wait()
				staleSuccess(stale, at-1)
				setFlight(cache, replacement)
				if cl := cache.claim(t.Context(), false, stale, true); cl.f != replacement || cl.lead || stale.next != replacement {
					t.Fatalf("the first re-claim = %+v with replacement %p, want to join the listed %p", cl, stale.next, replacement)
				}
				setFlight(cache, nil)
				replacement.err, replacement.through = errReplaced, at
				if tc.mark {
					replacement.through, _ = c.MarkUnknown(series, at)
				}
				if tc.move {
					c.MarkUnknown(series, at)
				}
				close(replacement.done)
				close(stale.done)
				l := <-late
				if tc.move {
					if l.err != nil || l.d == nil {
						t.Errorf("late waiter = (%p, %v), want a detection of its own run", l.d, l.err)
					}
					wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
					return
				}
				if !errors.Is(l.err, errReplaced) {
					t.Errorf("late waiter = (%p, %v), want the replacement's failure", l.d, l.err)
				}
				wantRequests(t, f)
			})
		})
	}
}
