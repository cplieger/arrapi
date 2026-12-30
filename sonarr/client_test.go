package sonarr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/arrtest"
	"github.com/cplieger/go/core/masked"
)

// A proxy that restarts takes the connection and closes it before the TLS handshake ends.
func TestAHangUpInTheHandshakeIsAskedAgain(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var asked atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			asked.Add(1)
			_, _ = c.Read(make([]byte, 4096)) // closing over unread bytes would send a reset
			_ = c.Close()
		}
	}()
	c, err := New("https://"+l.Addr().String(), testKey, WithMaxAttempts(3), WithBaseDelay(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	_, err = c.Tags(t.Context())
	if n := asked.Load(); err == nil || n != 3 {
		t.Errorf("asked %d times, err %v, want 3 times and an error", n, err)
	}
}

func TestNewMakesNoRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	before := runtime.NumGoroutine()
	c, err := New(srv.URL, testKey, WithMaxAttempts(2), WithTimeout(time.Second))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("New started %d goroutines", after-before)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("New sent %d requests, want none", n)
	}
}

// TestNewRefusesAKeyAnEncoderRewrites: a key outside letters, digits, '.', '_' and
// '-' is refused with a sentence naming the rule, never the key; Sonarr's and Radarr's
// own keys are 32 hex digits (ConfigFileProvider.cs, Guid.NewGuid without dashes).
func TestNewRefusesAKeyAnEncoderRewrites(t *testing.T) {
	const refusal = "arrapi: key may hold only letters, digits, '.', '_' and '-'"
	for _, key := range []string{"bad key", "bad+key", "bad%2Fkey", "bad~key", "bad\"key"} {
		c, err := New("http://sonarr.test", masked.NewSecret(key))
		if err == nil {
			c.Close()
			t.Errorf("New(%q) accepted the key", key)
			continue
		}
		if err.Error() != refusal {
			t.Errorf("New(%q) = %q, want %q", key, err.Error(), refusal)
		}
	}
	c, err := New("http://sonarr.test", masked.NewSecret("0123456789abcdef0123456789abcdef")) // gitleaks:allow (fake key)
	if err != nil {
		t.Fatalf("New refused a provider-format key: %v", err)
	}
	c.Close()
}

func TestNewErrorNeverRendersURLOrKey(t *testing.T) {
	const secret = "pw-9f3a"
	for name, tc := range map[string]struct{ url, hidden string }{
		"a key in the query":            {"http://sonarr.test/?apikey=" + testKeyText, testKeyText},
		"a password in a malformed URL": {"https://u:" + secret + "@exa mple", secret},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := New(tc.url, testKey)
			if err == nil {
				c.Close()
				t.Fatal("New accepted the URL")
			}
			for e := err; e != nil; e = errors.Unwrap(e) {
				if s := e.Error(); strings.Contains(s, tc.hidden) || strings.Contains(s, tc.url) {
					t.Errorf("error %T renders the input: %q", e, s)
				}
			}
			if s := fmt.Sprintf("%+v", err); strings.Contains(s, tc.hidden) {
				t.Errorf("%%+v renders the input: %q", s)
			}
		})
	}
}

func TestWithHTTPClientCarriesDetectionProbes(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	if _, err := c.Series(t.Context()); err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantRequests(t, f, join(detectV4, []string{v4Series})...)
}

func TestInfo(t *testing.T) {
	for name, tc := range map[string]struct {
		serve    func(*fake) *fake
		want     Info
		requests []string
	}{
		"Sonarr v4 (API v3)": {
			serve: func(f *fake) *fake { return f.sonarr4(v4) },
			want:  Info{Version: v4, API: arrapi.APIv3, Features: Features{}},
		},
		"Sonarr v5 (API v5)": {
			serve: func(f *fake) *fake { return f.sonarr5(v5) },
			want: Info{Version: v5, API: arrapi.APIv5, Features: Features{
				SeriesOrders: true, SeasonTitles: true, Translations: true, AnimeIDs: true,
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := tc.serve(newFake())
			c := newClient(t, f)
			for range 2 {
				got, err := c.Info(t.Context())
				if err != nil {
					t.Fatalf("Info: %v", err)
				}
				assertFields(t, got, tc.want)
			}
			if n := count(f, "GET /api"); n != 2 {
				t.Errorf("two Info calls sent %d GET /api, want a fresh detection each", n)
			}
		})
	}
}

func TestInfoDetectionServesTheNextRead(t *testing.T) {
	f := newFake().sonarr5(v5)
	c := newClient(t, f)
	if _, err := c.Info(t.Context()); err != nil {
		t.Fatalf("Info: %v", err)
	}
	f.clearLog()
	if _, err := c.Series(t.Context()); err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantRequests(t, f, v5Series)
}

func TestInfoReportsDeprecated(t *testing.T) {
	const v6 = "6.0.0.1"
	f := newFake().sonarr5(v6)
	f.on("GET /api", ans(200, v6, apiBody("v6", "v5")))
	f.on("GET /api/v6/system/status", ans(200, v6, statusBody("Sonarr", v6)))
	got, err := newClient(t, f).Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if got.API != arrapi.APIv5 || !got.Deprecated {
		t.Errorf("Info = %+v, want Sonarr v6 (API v5) reported deprecated", got)
	}
}

// Info, Pinned.Info and Check report the status answer's instanceName; an answer
// without one reports "".
func TestInfoReportsInstanceName(t *testing.T) {
	const name = "Sonarr (4K)"
	for label, tc := range map[string]struct {
		serve     func(*fake) *fake
		v, status string
	}{
		"Sonarr v4 (API v3)": {func(f *fake) *fake { return f.sonarr4(v4) }, v4, "GET /api/v3/system/status"},
		"Sonarr v5 (API v5)": {func(f *fake) *fake { return f.sonarr5(v5) }, v5, "GET /api/v5/system/status"},
	} {
		t.Run(label, func(t *testing.T) {
			f := tc.serve(newFake())
			f.on(tc.status, ans(200, tc.v, `{"appName":"Sonarr","version":"`+tc.v+`","instanceName":"`+name+`"}`))
			c := newClient(t, f)
			info, err := c.Info(t.Context())
			if err != nil {
				t.Fatalf("Info: %v", err)
			}
			checked, err := checkVia(t, f, fakeBase, testKey)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			for via, got := range map[string]Info{"Info": info, "Pinned.Info": pin(t, c).Info(), "Check": checked} {
				if got.InstanceName != name || got.Version != tc.v {
					t.Errorf("%s = %+v, want InstanceName %q at %s", via, got, name, tc.v)
				}
			}
			f.on(tc.status, ans(200, tc.v, statusBody("Sonarr", tc.v)))
			if got, err := c.Info(t.Context()); err != nil || got.InstanceName != "" {
				t.Errorf("Info without instanceName = %+v, %v; want InstanceName \"\"", got, err)
			}
		})
	}
}

func TestInfoAfterAContradictionDuringItsRunIsServerChanged(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f, WithMaxAttempts(1))
	cached(t, c, f)
	hold, release := releaser(t)
	atStatus := make(chan struct{})
	f.on("GET /api/v3/system/status", then(func() { close(atStatus) }, held(hold, ans(200, v4, statusBody("Sonarr", v4)))))
	done := make(chan error, 1)
	go func() { _, err := c.Info(t.Context()); done <- err }()
	<-atStatus
	f.on(v4Series, ans(404, v5, ""))
	_, _ = c.Series(t.Context())
	release()
	if e := wantChanged(t, <-done); e.To != "" {
		t.Errorf("ServerChangedError.To = %q, want \"\": the status answer named the run's version again", e.To)
	}
}

func TestInfoBoundedFiveSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake().sonarr4(v4)
		never := make(chan struct{})
		f.on("GET /api", held(never, ans(200, v4, apiBody("v3"))))
		c := newClient(t, f, WithTimeout(time.Hour))
		start := time.Now()
		_, err := c.Info(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Info err = %v, want context.DeadlineExceeded", err)
		}
		if took := time.Since(start); took != 5*time.Second {
			t.Errorf("Info took %v, want 5s", took)
		}
	})
}

func TestDetectConcurrentFirstCallsShareOneDetection(t *testing.T) {
	f := newFake().sonarr4(v4)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, testKey)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := c.Series(t.Context()); err != nil {
				t.Errorf("Series: %v", err)
			}
		})
	}
	wg.Wait()
	if n := count(f, "GET /api"); n != 1 {
		t.Errorf("16 first calls sent %d GET /api, want 1", n)
	}
	if n := count(f, v4Series); n != 16 {
		t.Errorf("16 first calls sent %d series reads, want 16", n)
	}
}

func TestUpgradeMidRunSwitchesToSonarrV5APIv5(t *testing.T) {
	const upgraded = "5.0.0.1"
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.sonarr5(upgraded)
	f.on(v4Series, ans(200, upgraded, notAList))
	f.on(v5Series, ans(200, upgraded, v5SeriesList))
	got, err := c.Series(t.Context())
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Five Show")
	wantRequests(t, f, join([]string{v4Series}, detectV5, []string{v5Series})...)
}

func TestRestoreToSonarr4SwitchesToSonarrV4APIv3(t *testing.T) {
	f := newFake().sonarr5(v5)
	c := newClient(t, f)
	cached(t, c, f)
	const restored = "4.0.21.1"
	f.sonarr4(restored)
	f.on("GET /api/v5/series/7", ans(404, restored, ""))
	f.on("GET /api/v3/series/7", ans(200, restored, `{"id":7,"title":"Back on Four"}`))
	s, found, err := c.SeriesByID(t.Context(), 7)
	if err != nil || !found || s.Title != "Back on Four" {
		t.Fatalf("SeriesByID = (%+v, %v, %v), want the series found on /api/v3", s, found, err)
	}
	wantRequests(t, f, join([]string{"GET /api/v5/series/7"}, detectV4, []string{"GET /api/v3/series/7"})...)
}

func TestMinorUpgradeRedetectsAndReissues(t *testing.T) {
	const upgraded = "4.0.21.1"
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.sonarr4(upgraded)
	f.on(v4Series, ans(200, upgraded, v4SeriesList))
	got, err := c.Series(t.Context())
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Four Show")
	wantRequests(t, f, join([]string{v4Series}, detectV4, []string{v4Series})...)
}

func TestRepointToRadarrOnSharedRouteIsWrongApp(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.radarr(vRadarr)
	f.on("GET /api/v3/tag", ans(200, vRadarr, `[{"id":1,"label":"radarr-tag"}]`))
	tags, err := c.Tags(t.Context())
	wantUnsupported(t, err, arrapi.ReasonWrongApp)
	if tags != nil {
		t.Errorf("Tags = %v, want none", tags)
	}
	wantRequests(t, f, join([]string{"GET /api/v3/tag"}, detectV4)...)
	f.clearLog()
	_, err = c.Tags(t.Context())
	wantUnsupported(t, err, arrapi.ReasonWrongApp)
	wantRequests(t, f, detectV4...)
}

func TestInfoDuringCallDoesNotMaskUpgrade(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	hold, release := releaser(t)
	arrived := make(chan struct{})
	f.on(v4Series, then(func() { close(arrived) }, held(hold, ans(200, v5, notAList))))
	done := make(chan error, 1)
	var got []Series
	go func() {
		var err error
		got, err = c.Series(t.Context())
		done <- err
	}()
	<-arrived
	f.sonarr5(v5)
	f.on(v5Series, ans(200, v5, v5SeriesList))
	if info, err := c.Info(t.Context()); err != nil || info.API != arrapi.APIv5 {
		t.Fatalf("Info = (%+v, %v), want Sonarr v5 (API v5)", info, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Five Show")
	wantRequests(t, f, join([]string{v4Series}, detectV5, []string{v5Series})...)
}

// missingParent404 is the header-less 404 Sonarr's exception pipeline writes for an
// unknown series id on a list path, as recorded from both servers: no
// X-Application-Version, a JSON message and a stack trace.
var missingParent404 = ans(404, "", `{"message":"Series with ID 99999999 does not exist","description":"NzbDrone.Core.Datastore.ModelNotFoundException: ..."}`)

func TestHeaderless404IsStatusAndKeepsTheDetection(t *testing.T) {
	for name, tc := range map[string]struct {
		route string
		call  func(*Client) error
	}{
		"a list path": {"GET /api/v3/episodefile", func(c *Client) error {
			_, err := c.EpisodeFiles(t.Context(), 99999999)
			return err
		}},
		"a by-id read": {"GET /api/v3/series/5", func(c *Client) error {
			_, found, err := c.SeriesByID(t.Context(), 5)
			if found {
				t.Error("SeriesByID found a series in a header-less 404")
			}
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			c := newClient(t, f)
			cached(t, c, f)
			f.on(tc.route, missingParent404)
			wantStatus(t, tc.call(c), 404)
			wantRequests(t, f, tc.route)
			f.clearLog()
			if _, err := c.Series(t.Context()); err != nil {
				t.Fatalf("next Series: %v", err)
			}
			wantRequests(t, f, v4Series)
		})
	}
}

// A header-less error does not tell that the server was replaced; the next answer that
// names its version does, before anything of it is decoded.
func TestHeaderlessErrorAfterReplacementThenAVersion(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.sonarr5(v5)
	f.on("GET /api/v3/episodefile", missingParent404)
	f.on(v4Series, ans(200, v5, notAList))
	f.on(v5Series, ans(200, v5, v5SeriesList))
	_, err := c.EpisodeFiles(t.Context(), 99999999)
	wantStatus(t, err, 404)
	got, err := c.Series(t.Context())
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Five Show")
	wantRequests(t, f, join([]string{"GET /api/v3/episodefile", v4Series}, detectV5, []string{v5Series})...)
}

func TestSeriesByIDAbsent(t *testing.T) {
	for name, body := range map[string]string{
		"an empty body":         "",
		"a ProblemDetails body": `{"type":"https://tools.ietf.org/html/rfc9110#section-15.5.5","title":"Not Found","status":404}`,
		"a Sonarr message body": `{"message":"NotFound"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			c := newClient(t, f)
			cached(t, c, f)
			f.on("GET /api/v3/series/9", ans(404, v4, body))
			s, found, err := c.SeriesByID(t.Context(), 9)
			if err != nil || found {
				t.Fatalf("SeriesByID = (%+v, %v, %v), want absent", s, found, err)
			}
			assertFields(t, s, Series{})
			wantRequests(t, f, "GET /api/v3/series/9")
		})
	}
}

func TestHeaderless200IsRefused(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.on(v4Series, ans(200, "", v4SeriesList))
	got, err := c.Series(t.Context())
	wantUnsupported(t, err, arrapi.ReasonNoVersionHeader)
	if got != nil {
		t.Errorf("Series decoded a header-less answer: %+v", got)
	}
	wantRequests(t, f, v4Series)
}

func TestHeaderlessErrorsCostNoDetection(t *testing.T) {
	for name, tc := range map[string]struct {
		code int
		data int // data requests per call
	}{
		"header-less 404s": {404, 1},
		"header-less 500s": {500, 3},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFake().sonarr4(v4)
				c := newClient(t, f)
				cached(t, c, f)
				f.on(v4Series, ans(tc.code, "", ""))
				for call := range 3 {
					_, err := c.Series(t.Context())
					wantStatus(t, err, tc.code)
					if n := count(f, "GET /api"); n != 0 {
						t.Errorf("call %d made %d detections, want none", call, n)
					}
					if n := count(f, v4Series); n != tc.data {
						t.Errorf("call %d sent %d data requests, want %d", call, n, tc.data)
					}
					f.clearLog()
				}
			})
		})
	}
}

func TestHeaderlessFiveXXIsRetried(t *testing.T) {
	for name, tc := range map[string]struct {
		answers  []step
		attempts int
		code     int // 0: success
		data     int
	}{
		"502 then 200":                  {[]step{ans(502, "", ""), ans(200, v4, v4SeriesList)}, 3, 0, 2},
		"502 then 502 under 2 attempts": {[]step{ans(502, "", "")}, 2, 502, 2},
		"502, a headered 503, then 200": {[]step{ans(502, "", ""), ans(503, v4, ""), ans(200, v4, v4SeriesList)}, 3, 0, 3},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFake().sonarr4(v4)
				c := newClient(t, f, WithMaxAttempts(tc.attempts))
				cached(t, c, f)
				f.on(v4Series, tc.answers...)
				got, err := c.Series(t.Context())
				if tc.code != 0 {
					wantStatus(t, err, tc.code)
				} else {
					if err != nil {
						t.Fatalf("Series: %v", err)
					}
					wantTitle(t, got, "Sonarr Four Show")
				}
				if n := count(f, "GET /api"); n != 0 {
					t.Errorf("Series made %d detections, want none", n)
				}
				if n := count(f, v4Series); n != tc.data {
					t.Errorf("Series sent %d data requests, want %d", n, tc.data)
				}
			})
		})
	}
}

func TestReadRetriesByTheStatusRule(t *testing.T) {
	t.Run("408 then 200 is retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			c := newClient(t, f)
			cached(t, c, f)
			f.on(v4Series, ans(408, v4, ""), ans(200, v4, v4SeriesList))
			got, err := c.Series(t.Context())
			if err != nil {
				t.Fatalf("Series: %v", err)
			}
			wantTitle(t, got, "Sonarr Four Show")
			wantRequests(t, f, v4Series, v4Series)
		})
	})
	t.Run("501 is returned at once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			c := newClient(t, f)
			cached(t, c, f)
			f.on(v4Series, ans(501, v4, ""), ans(200, v4, v4SeriesList))
			_, err := c.Series(t.Context())
			wantStatus(t, err, 501)
			wantRequests(t, f, v4Series)
		})
	})
}

func TestInfoSendsOneProbeOverA408(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake().sonarr4(v4)
		f.on("GET /api", ans(408, "", ""), ans(200, v4, apiBody("v3")))
		_, err := newClient(t, f).Info(t.Context())
		wantStatus(t, err, 408)
		wantRequests(t, f, "GET /api")
	})
}

func TestFirstCallHeaderlessFiveXXRetriesOnItsDetection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake().sonarr4(v4)
		c := newClient(t, f)
		f.on(v4Series, ans(503, "", ""), ans(200, v4, v4SeriesList))
		got, err := c.Series(t.Context())
		if err != nil {
			t.Fatalf("Series: %v", err)
		}
		wantTitle(t, got, "Sonarr Four Show")
		wantRequests(t, f, join(detectV4, []string{v4Series, v4Series})...)
		f.clearLog()
		if _, err := c.Series(t.Context()); err != nil {
			t.Fatalf("second Series: %v", err)
		}
		wantRequests(t, f, v4Series)
	})
}

func TestRetryAfterReplacementNeverDecoded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake().sonarr4(v4)
		c := newClient(t, f)
		replace := func() {
			f.sonarr5(v5)
			f.on(v4Series, ans(500, "", ""), ans(200, v5, notAList))
			f.on(v5Series, ans(200, v5, v5SeriesList))
		}
		f.on("GET /api/v3/system/status", then(replace, ans(200, v4, statusBody("Sonarr", v4))))
		got, err := c.Series(t.Context())
		wantChanged(t, err)
		if got != nil {
			t.Errorf("Series decoded %+v", got)
		}
		wantRequests(t, f, join(detectV4, []string{v4Series, v4Series})...)
		f.clearLog()
		got, err = c.Series(t.Context())
		if err != nil {
			t.Fatalf("next Series: %v", err)
		}
		wantTitle(t, got, "Sonarr Five Show")
		wantRequests(t, f, join(detectV5, []string{v5Series})...)
	})
}

func TestPendingHeaderlessRedirectWindow(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	f.sonarr5(v5)
	hold, release := releaser(t)
	atHop := make(chan struct{})
	f.on(v4Series, redirect("", "/hop/series"))
	f.on("GET /hop/series", then(func() { close(atHop) }, held(hold, ans(200, v5, notAList))))
	f.on("GET /api/v3/tag", ans(200, v5, notAList))
	f.on("GET /api/v5/tag", ans(200, v5, `[{"id":3,"label":"five"}]`))
	f.on(v5Series, ans(200, v5, v5SeriesList))
	done := make(chan error, 1)
	var series []Series
	go func() {
		var err error
		series, err = c.Series(t.Context())
		done <- err
	}()
	<-atHop
	tags, err := c.Tags(t.Context())
	if err != nil || len(tags) != 1 || tags[0].Label != "five" {
		t.Fatalf("Tags = (%v, %v), want the /api/v5/tag answer", tags, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, series, "Sonarr Five Show")
	wantRequests(t, f, join([]string{v4Series, "GET /hop/series", "GET /api/v3/tag"}, detectV5,
		[]string{"GET /api/v5/tag", v5Series})...)
}

func TestRedirectAnswerEndsDetection(t *testing.T) {
	const upgraded = "5.0.0.1"
	setup := func(t *testing.T) (*Client, *fake, string) {
		f := newFake().sonarr4(v4)
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		c, err := New(srv.URL, testKey, WithBaseDelay(time.Millisecond), WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(c.Close)
		cached(t, c, f)
		f.sonarr5(upgraded)
		f.on(v5Series, ans(200, upgraded, v5SeriesList))
		return c, f, srv.URL
	}
	t.Run("another origin is refused and the next call detects", func(t *testing.T) {
		c, f, _ := setup(t)
		f.on(v4Series, redirect(upgraded, "http://other.invalid/api/v3/series"))
		if _, err := c.Series(t.Context()); err == nil {
			t.Fatal("Series followed a redirect to another origin")
		}
		wantRequests(t, f, v4Series)
		f.clearLog()
		if _, err := c.Series(t.Context()); err != nil {
			t.Fatalf("next Series: %v", err)
		}
		wantRequests(t, f, join(detectV5, []string{v5Series})...)
	})
	for name, location := range map[string]string{
		"a malformed Location": "http://[::1",
		"a same-origin target": "/hop/series",
	} {
		t.Run(name, func(t *testing.T) {
			c, f, _ := setup(t)
			f.on(v4Series, redirect(upgraded, location))
			got, err := c.Series(t.Context())
			if err != nil {
				t.Fatalf("Series: %v", err)
			}
			wantTitle(t, got, "Sonarr Five Show")
			wantRequests(t, f, join([]string{v4Series}, detectV5, []string{v5Series})...)
		})
	}
}

// idleCounter counts CloseIdleConnections calls on the transport it wraps.
type idleCounter struct {
	http.RoundTripper
	closed atomic.Int32
}

func (i *idleCounter) CloseIdleConnections() { i.closed.Add(1) }

func TestCloseReleasesTheCallerTransportsIdleConnections(t *testing.T) {
	tr := &idleCounter{RoundTripper: newFake().sonarr4(v4)}
	c, err := New(fakeBase, testKey, WithHTTPClient(&http.Client{Transport: tr}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c.Close()
	c.Close()
	if n := tr.closed.Load(); n != 2 {
		t.Errorf("CloseIdleConnections ran %d times, want 2", n)
	}
}

func TestDetectJudgesTheStatusInOrder(t *testing.T) {
	for name, tc := range map[string]struct {
		status step
		want   arrapi.UnsupportedReason
	}{
		"another application naming no version": {ans(200, v4, `{"appName":"Radarr"}`), arrapi.ReasonNotAPI},
		"another application with no header":    {ans(200, "", statusBody("Radarr", v4)), arrapi.ReasonWrongApp},
		"Sonarr with no header":                 {ans(200, "", statusBody("Sonarr", v4)), arrapi.ReasonNoVersionHeader},
		"Sonarr with a repeated header": {func(w http.ResponseWriter, _ *http.Request) error {
			w.Header()["X-Application-Version"] = []string{v4, v4}
			_, err := io.WriteString(w, statusBody("Sonarr", v4))
			return err
		}, arrapi.ReasonNoVersionHeader},
	} {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, API root hidden %v", name, hidden), func(t *testing.T) {
				f := newFake().sonarr4(v4)
				if hidden {
					f.on("GET /api", ans(404, v4, ""))
				}
				f.on("GET /api/v3/system/status", tc.status)
				_, err := newClient(t, f).Info(t.Context())
				wantUnsupported(t, err, tc.want)
			})
		}
	}
}

// A web page in place of Sonarr: the first read misses the header, and the next one finds
// out what answers.
func TestAWebPageInPlaceOfTheServerIsNamed(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	cached(t, c, f)
	page := ans(200, "", "<html>sign in</html>")
	for _, route := range []string{"GET /api", "GET /api/v3/system/status", "GET /api/v5/system/status", v4Series} {
		f.on(route, page)
	}
	_, err := c.Series(t.Context())
	wantUnsupported(t, err, arrapi.ReasonNoVersionHeader)
	_, err = c.Series(t.Context())
	wantUnsupported(t, err, arrapi.ReasonNotAPI)
}

// A failed Info says nothing about the server, so a first read that is still detecting
// goes on.
func TestAFailedInfoDoesNotEndAFirstRead(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	hold, release := releaser(t)
	atStatus := make(chan struct{})
	f.on("GET /api/v3/system/status",
		then(func() { close(atStatus) }, held(hold, ans(200, v4, statusBody("Sonarr", v4)))),
		ans(502, "", ""))
	done := make(chan error, 1)
	go func() { _, err := c.Series(t.Context()); done <- err }()
	<-atStatus
	_, err := c.Info(t.Context())
	wantStatus(t, err, 502)
	release()
	if err := <-done; err != nil {
		t.Errorf("Series = %v, want its data", err)
	}
}

// A proxy's error in the middle of a detection is tried again, as at its start.
func TestADetectionRetriesAnErrorWithoutAVersion(t *testing.T) {
	f := newFake().sonarr4(v4)
	f.on("GET /api/v3/system/status", ans(502, "", ""), ans(200, v4, statusBody("Sonarr", v4)))
	c := newClient(t, f)
	if err := c.RescanSeries(t.Context(), 1); err != nil {
		t.Fatalf("RescanSeries: %v", err)
	}
	wantRequests(t, f, "GET /api", "GET /api/v3/system/status", "GET /api/v3/system/status", v4Command)
}

// A server that sends an error's first line and then hangs: the error comes after a
// moment, and the connection test names what the status says.
func TestAnErrorWhoseBodyHangs(t *testing.T) {
	for code, reason := range map[int]arrapi.CheckReason{
		401: arrapi.CheckKey, 404: arrapi.CheckBasePath, 502: arrapi.CheckServer,
	} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				srv := arrtest.New(t, arrtest.Sonarr5)
				hang := func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Length", "100")
					w.WriteHeader(code)
					_ = http.NewResponseController(w).Flush()
					<-r.Context().Done()
				}
				srv.Handle("/", hang)
				hc := WithHTTPClient(srv.Client())
				start := time.Now()
				_, err := Check(t.Context(), fakeBase, testKey, hc)
				wantCheck(t, err, reason)
				wantStatus(t, err, code)
				if took := time.Since(start); took > 3*time.Second {
					t.Errorf("Check took %v, want a moment for each request", took)
				}
				c, err := New(fakeBase, testKey, hc, WithMaxAttempts(1), WithLogger(slog.New(slog.DiscardHandler)))
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				start = time.Now()
				_, err = c.Series(t.Context())
				wantStatus(t, err, code)
				if took := time.Since(start); took > 3*time.Second {
					t.Errorf("Series took %v, want a moment for each request", took)
				}
			})
		})
	}
}

// The server took the grab, so a body that hangs behind its 200 holds nobody up.
func TestAnAcceptedGrabWhoseBodyHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.New(t, arrtest.Sonarr5)
		srv.Handle("/api/v5/release", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Application-Version", srv.Version())
			w.Header().Set("Content-Length", "100")
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		})
		c, err := New(fakeBase, testKey, WithHTTPClient(srv.Client()), WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		start := time.Now()
		if err := c.Grab(t.Context(), "guid", 1); err != nil {
			t.Errorf("Grab = %v, want nil", err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("Grab took %v, want a moment", took)
		}
	})
}

// A grab's refusal is read to its end, since its text gives the reason.
func TestASlowGrabRefusalKeepsItsReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.New(t, arrtest.Sonarr5)
		srv.Handle("/api/v5/release", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Application-Version", srv.Version())
			w.WriteHeader(http.StatusNotFound)
			_ = http.NewResponseController(w).Flush()
			time.Sleep(5 * time.Second)
			_, _ = io.WriteString(w, `{"message":"Couldn't find requested release in cache, try searching again"}`)
		})
		c, err := New(fakeBase, testKey, WithHTTPClient(srv.Client()), WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		err = c.Grab(t.Context(), "guid", 1)
		if ge, ok := errors.AsType[*arrapi.GrabError](err); !ok || ge.Reason != arrapi.GrabNotCached {
			t.Errorf("Grab = %v, want a *GrabError with GrabNotCached", err)
		}
	})
}
