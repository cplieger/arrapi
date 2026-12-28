package detect

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

func TestSessionReadReusesANewerAgreeingDetection(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	installed(t, c, f, arrapi.AppSonarr)
	const upgraded = "4.0.21.1"
	hold, release := releaser(t)
	arrived := make(chan struct{})
	f.on("GET "+series, then(func() { close(arrived) }, held(hold, ans(200, upgraded, `{"stale":true}`))), ans(200, upgraded, `[1,2]`))
	done := make(chan error, 1)
	var out []any
	go func() { done <- s.Read(t.Context(), readSeries(&out)) }()
	<-arrived
	serveSonarr4(f, upgraded)
	f.on("GET "+series, ans(200, upgraded, `[1,2]`))
	if _, err := s.Info(t.Context()); err != nil {
		t.Fatalf("Info: %v", err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(out) != 2 {
		t.Errorf("Read decoded %v, want the answer on the newer detection", out)
	}
	wantRequests(t, f, "GET "+series, "GET /api", "GET /api/v3/system/status", "GET "+series)
}

func TestSessionReadRunsOnceItsReuseIsSpent(t *testing.T) {
	const vB, vC = "4.0.21.1", "4.0.22.1"
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	installed(t, c, f, arrapi.AppSonarr)
	upgrade := func(v string) func() {
		return func() {
			if _, err := s.Info(t.Context()); err != nil {
				t.Errorf("Info at %s: %v", v, err)
			}
		}
	}
	f.on("GET /api", ans(200, vB, apiBodyNoDeprecated("v3")), ans(200, vC, apiBodyNoDeprecated("v3")))
	f.on("GET /api/v3/system/status", ans(200, vB, statusBody("Sonarr", vB)), ans(200, vC, statusBody("Sonarr", vC)))
	f.on("GET "+series, then(upgrade(vB), ans(200, vB, `[]`)), then(upgrade(vC), ans(200, vC, `[]`)), ans(200, vC, `[{"id":1}]`))
	var out []any
	if err := s.Read(t.Context(), readSeries(&out)); err != nil || len(out) != 1 {
		t.Fatalf("Read = %v with %v, want the series of its own run", err, out)
	}
	wantRequests(t, f, "GET "+series, "GET /api", "GET /api/v3/system/status", "GET "+series, "GET /api", "GET /api/v3/system/status",
		"GET /api", "GET /api/v3/system/status", "GET "+series)
}

func TestSessionCacheRunEvenWithADetectionInstalled(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	installed(t, c, f, arrapi.AppSonarr)
	if _, err := s.cache.run(t.Context()); err != nil {
		t.Fatalf("run: %v", err)
	}
	wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
}

func TestSessionAttributedErrorKeepsTheDetection(t *testing.T) {
	for name, tc := range map[string]struct {
		code, sends int
	}{"a 404": {404, 1}, "a 500, retried": {500, 3}} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			serveSonarr4(f, v4)
			c := newClient(t, f, transport.Config{})
			s := newSession(c)
			d := installed(t, c, f, arrapi.AppSonarr)
			f.on("GET "+series, ans(tc.code, v4, `{"message":"no"}`))
			var out []any
			wantStatus(t, s.Read(t.Context(), readSeries(&out)), tc.code)
			if c.Current() != d {
				t.Error("an answer carrying the sent header dropped the detection")
			}
			want := make([]string, tc.sends)
			for i := range want {
				want[i] = "GET " + series
			}
			wantRequests(t, f, want...)
		})
	}
}

func TestSessionHeaderlessErrorKeepsTheDetection(t *testing.T) {
	for _, code := range []int{404, 400} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			f := newFake()
			serveSonarr4(f, v4)
			c := newClient(t, f, transport.Config{})
			s := newSession(c)
			installed(t, c, f, arrapi.AppSonarr)
			f.on("GET "+series, ans(code, "", `{"message":"Series with ID 99999999 does not exist"}`), ans(200, v4, "[]"))
			var out []any
			wantStatus(t, s.Read(t.Context(), readSeries(&out)), code)
			wantRequests(t, f, "GET "+series)
			f.clearLog()
			if err := s.Read(t.Context(), readSeries(&out)); err != nil {
				t.Fatalf("next Read: %v", err)
			}
			wantRequests(t, f, "GET "+series)
		})
	}
}

func TestSessionFirstReadHeaderless503Then200(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	f.on("GET "+series, ans(503, "", ""), ans(200, v4, `[{"id":7}]`))
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	var out []any
	if err := s.Read(t.Context(), readSeries(&out)); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(out) != 1 {
		t.Errorf("Read decoded %v", out)
	}
	wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET "+series, "GET "+series)
	f.clearLog()
	if err := s.Read(t.Context(), readSeries(&out)); err != nil {
		t.Fatalf("next Read: %v", err)
	}
	wantRequests(t, f, "GET "+series)
}

func TestSessionHeaderlessSuccessIsNotSentAgain(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	installed(t, c, f, arrapi.AppSonarr)
	f.on("GET "+series, ans(200, "", "[]"), ans(200, v4, "[]"))
	out := []any{"untouched"}
	wantUnsupported(t, s.Read(t.Context(), readSeries(&out)), arrapi.ReasonNoVersionHeader)
	if len(out) != 1 {
		t.Errorf("a header-less success was decoded: %v", out)
	}
	wantRequests(t, f, "GET "+series)
	f.clearLog()
	if err := s.Read(t.Context(), readSeries(&out)); err != nil {
		t.Fatalf("next Read: %v", err)
	}
	wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET "+series)
}

func TestSessionMutate(t *testing.T) {
	const post = "POST /api/v3/command"
	t.Run("detects fresh with a detection installed and sends one POST", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		s := newSession(c)
		installed(t, c, f, arrapi.AppSonarr)
		if err := s.Mutate(t.Context(), rescan); err != nil {
			t.Fatalf("Mutate: %v", err)
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", post)
	})
	t.Run("a 503 is sent once", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		f.on(post, ans(503, v4, ""))
		s := newSession(newClient(t, f, transport.Config{}))
		wantStatus(t, s.Mutate(t.Context(), rescan), 503)
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", post)
	})
	t.Run("row 10 a failure from another version", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		f.on(post, ans(500, "5.0.0.1", ""))
		s := newSession(newClient(t, f, transport.Config{}))
		err := s.Mutate(t.Context(), rescan)
		e, ok := errors.AsType[*arrapi.ServerChangedError](err)
		if !ok || e.Status == nil || e.Status.Code != 500 || errors.Is(err, arrapi.ErrCommandOutcomeUnknown) {
			t.Fatalf("error = %v, want a ServerChangedError carrying the 500", err)
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", post)
	})
	t.Run("nothing is sent after an answer of another version", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		f.on("GET /api/v3/tag", ans(500, "5.0.0.1", ""))
		s := newSession(newClient(t, f, transport.Config{}))
		err := s.Mutate(t.Context(), func(ctx context.Context, d *transport.Detection, e engine) transport.Result {
			var out []any
			e.c.GetJSON(ctx, d, "/api/v3/tag", transport.MaxListBytes, &out)
			return rescan(ctx, d, e)
		})
		if _, ok := errors.AsType[*arrapi.ServerChangedError](err); !ok {
			t.Fatalf("error = %v (%T), want *arrapi.ServerChangedError", err, err)
		}
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api/v3/tag")
	})
}

// A command's 2xx that cannot be attributed is an unknown outcome; only one that names
// another version makes the next read detect first.
func TestUnattributedCommandAnswer(t *testing.T) {
	const post = "POST /api/v3/command"
	unknown := map[string]struct {
		post  step
		next  string // the next read's first request
		check func(t *testing.T, err error)
	}{
		"a header-less 2xx": {ans(201, "", "{}"), "GET " + series, func(t *testing.T, err error) {
			wantUnsupported(t, err, arrapi.ReasonNoVersionHeader)
		}},
		"a 2xx from another version": {ans(201, "5.0.0.1", "{}"), "GET /api", func(t *testing.T, err error) {
			if e, ok := errors.AsType[*arrapi.ServerChangedError](err); !ok || e.To != "5.0.0.1" || e.Status != nil {
				t.Errorf("error = %v, want a ServerChangedError to 5.0.0.1 without Status", err)
			}
		}},
	}
	for name, tc := range unknown {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			serveSonarr4(f, v4)
			f.on(post, tc.post)
			c := newClient(t, f, transport.Config{})
			s := newSession(c)
			err := s.Mutate(t.Context(), rescan)
			if !errors.Is(err, arrapi.ErrCommandOutcomeUnknown) {
				t.Fatalf("error = %v, want ErrCommandOutcomeUnknown", err)
			}
			tc.check(t, err)
			wantRequests(t, f, "GET /api", "GET /api/v3/system/status", post)
			f.clearLog()
			serveSonarr4(f, v4)
			var out []any
			if err := s.Read(t.Context(), readSeries(&out)); err != nil {
				t.Fatalf("next Read: %v", err)
			}
			if got := f.requests(); got[0] != tc.next {
				t.Errorf("next Read sent %q, want %s first", got, tc.next)
			}
		})
	}
}

func TestSessionInfo(t *testing.T) {
	t.Run("detects with a detection installed and one attempt per probe", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		c := newClient(t, f, transport.Config{})
		s := newSession(c)
		installed(t, c, f, arrapi.AppSonarr)
		f.on("GET /api/v3/system/status", ans(503, v4, ""))
		_, err := s.Info(t.Context())
		wantStatus(t, err, 503)
		wantRequests(t, f, "GET /api", "GET /api/v3/system/status")
	})
	for name, given := range map[string]time.Duration{"5 seconds without a deadline": 0, "a shorter deadline": 2 * time.Second, "a longer deadline": 9 * time.Second} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFake()
				serveSonarr4(f, v4)
				f.on("GET /api/v3/system/status", func(_ http.ResponseWriter, r *http.Request) error {
					<-r.Context().Done()
					return r.Context().Err()
				})
				s := newSession(newClient(t, f, transport.Config{}))
				start := time.Now()
				ctx, want := t.Context(), 5*time.Second
				if given > 0 {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, given)
					defer stop()
					want = given
				}
				if _, err := s.Info(ctx); err == nil {
					t.Fatal("Info succeeded against a stalled server")
				}
				if took := time.Since(start); took != want {
					t.Errorf("Info took %v, want %v", took, want)
				}
			})
		})
	}
}

func TestSessionCurrent(t *testing.T) {
	f := newFake()
	serveSonarr5(f, v5)
	c := newClient(t, f, transport.Config{})
	s := newSession(c)
	d, e, err := s.Current(t.Context())
	if err != nil || d == nil || e.prefix != "/api/v5" {
		t.Fatalf("Current = (%v, %q, %v)", d, e.prefix, err)
	}
	f.clearLog()
	if again, _, _ := s.Current(t.Context()); again != d {
		t.Error("Current detected again with a detection installed")
	}
	wantRequests(t, f)
}

// A pinned read's accept names the version of the detection it refuses,
// whatever reached the client between the move and the check: a success without a
// version, or an answer from the pin's version again.
func TestAdmitPinNamesTheRefusedDetection(t *testing.T) {
	f := newFake()
	serveSonarr4(f, v4)
	c := newClient(t, f, transport.Config{})
	pin := installed(t, c, f, arrapi.AppSonarr)
	serveSonarr5(f, v5)
	moved, err := run(t, c, arrapi.AppSonarr)
	if err != nil {
		t.Fatalf("detection of Sonarr 5: %v", err)
	}
	admit := admitPin(c, pin)
	if err := admit(&transport.Detection{Identity: pin.Identity, Epoch: moved.Epoch}); err != nil {
		t.Errorf("admit(the pin's identity) = %v, want nil", err)
	}
	for name, since := range map[string]func(*testing.T){
		"a success without a version since": func(*testing.T) { c.MarkUnknown("/api/v3/tag", c.State().Epoch) },
		"an answer from the pinned version since": func(t *testing.T) {
			serveSonarr4(f, v4)
			if _, err := run(t, c, arrapi.AppSonarr); err != nil {
				t.Fatalf("detection of Sonarr 4 again: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			since(t)
			e, ok := errors.AsType[*arrapi.ServerChangedError](admit(moved))
			if !ok {
				t.Fatal("admit(a Sonarr 5 detection) is not a *arrapi.ServerChangedError")
			}
			if e.From != v4 || e.To != v5 {
				t.Errorf("ServerChangedError From %q To %q, want From %q To %q", e.From, e.To, v4, v5)
			}
		})
	}
}

func TestSessionCheck(t *testing.T) {
	t.Run("a detection", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		d, err := newSession(newClient(t, f, transport.Config{})).Check(t.Context())
		if err != nil || d == nil || d.API != arrapi.APIv3 {
			t.Fatalf("Check = (%+v, %v), want the API v3 detection", d, err)
		}
	})
	t.Run("a failure", func(t *testing.T) {
		f := newFake()
		serveSonarr4(f, v4)
		f.on("GET /api/v3/system/status", ans(401, v4, ""))
		d, err := newSession(newClient(t, f, transport.Config{})).Check(t.Context())
		ce, ok := errors.AsType[*arrapi.CheckError](err)
		if d != nil || !ok || ce.Reason != arrapi.CheckKey {
			t.Fatalf("Check = (%+v, %v), want a CheckKey *arrapi.CheckError", d, err)
		}
	})
}
