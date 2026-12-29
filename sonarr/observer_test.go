package sonarr

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

// watcher records what the calls under test reported, in order.
type watcher struct {
	attempts []httpclient.Attempt
	outcomes []httpclient.Outcome
	mu       sync.Mutex
}

func (w *watcher) observer() httpclient.Observer {
	return httpclient.Observer{
		Attempt: func(a httpclient.Attempt) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.attempts = append(w.attempts, a)
		},
		Outcome: func(o httpclient.Outcome) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.outcomes = append(w.outcomes, o)
		},
	}
}

// numbers is the Number of each attempt reported, in order.
func (w *watcher) numbers() []int {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]int, 0, len(w.attempts))
	for _, a := range w.attempts {
		out = append(out, a.Number)
	}
	return out
}

// calls is the Attempts of each outcome reported, in order: one entry per call.
func (w *watcher) calls() []int {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]int, 0, len(w.outcomes))
	for _, o := range w.outcomes {
		out = append(out, o.Attempts)
	}
	return out
}

func (w *watcher) lastOutcome(t *testing.T) httpclient.Outcome {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.outcomes) == 0 {
		t.Fatal("no call was reported")
	}
	return w.outcomes[len(w.outcomes)-1]
}

// checkOpts are the options a Check in these tests runs with: f as its transport and
// o as its observer.
func checkOpts(f *fake, o httpclient.Observer) []Option {
	return []Option{
		WithHTTPClient(&http.Client{Transport: f}),
		WithLogger(slog.New(slog.DiscardHandler)),
		WithObserver(o),
	}
}

// TestObserverNumbersAttemptsPerArrapiCall pins the whole point of WithObserver: a
// read arrapi retried is one call of two attempts, numbered 1 and 2, while an observer
// on the caller's own transport sees each HTTP try as a call of its own, attempt 1 of
// 1. Each detection probe is a call too, and installing arrapi's observer does not
// stop the caller's.
func TestObserverNumbersAttemptsPerArrapiCall(t *testing.T) {
	f := newFake().sonarr4(v4)
	f.on(v4Series, ans(503, v4, ""), ans(200, v4, v4SeriesList))
	arr, tr := &watcher{}, &watcher{}
	// MaxAttempts -1 is httpclient's try-once, so only arrapi's loop retries and the
	// two observers see the same four round trips.
	caller := &http.Client{Transport: httpclient.NewRetryRoundTripper(f, httpclient.TransportConfig{
		Observer: tr.observer(), MaxAttempts: -1,
	})}
	c := newClient(t, f, WithHTTPClient(caller), WithObserver(arr.observer()))

	got, err := c.Series(t.Context())
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Four Show")
	wantRequests(t, f, join(detectV4, []string{v4Series, v4Series})...)

	// Two probes of one attempt each, then the read's two.
	if want := []int{1, 1, 2}; !slices.Equal(arr.calls(), want) {
		t.Errorf("arrapi calls = %v attempts each, want %v", arr.calls(), want)
	}
	if want := []int{1, 1, 1, 2}; !slices.Equal(arr.numbers(), want) {
		t.Errorf("arrapi attempt numbers = %v, want %v", arr.numbers(), want)
	}
	if want := []int{1, 1, 1, 1}; !slices.Equal(tr.calls(), want) {
		t.Errorf("transport calls = %v attempts each, want one try each: %v", tr.calls(), want)
	}
	if want := []int{1, 1, 1, 1}; !slices.Equal(tr.numbers(), want) {
		t.Errorf("transport attempt numbers = %v, want %v", tr.numbers(), want)
	}
	if o := arr.outcomes[2]; o.Err != nil {
		t.Errorf("the read's Outcome.Err = %v, want nil", o.Err)
	}
	if a := arr.attempts[2]; a.Status != http.StatusServiceUnavailable || a.Err == nil || a.Wait == 0 {
		t.Errorf("the read's first attempt = %+v, want a 503, its error and the wait before the retry", a)
	}
	// A succeeded attempt carries no status, as httpclient.Do's own does.
	if a := arr.attempts[3]; a.Status != 0 || a.Err != nil || a.Wait != 0 {
		t.Errorf("the read's second attempt = %+v, want no status, no error and no wait", a)
	}
}

// hintedKeyErr is a caller transport's error that renders the client's key, says it
// is worth another attempt and asks for a wait.
type hintedKeyErr struct{ wait time.Duration }

func (hintedKeyErr) Error() string                   { return "upstream refused key " + testKeyText }
func (hintedKeyErr) IsTransient() bool               { return true }
func (e hintedKeyErr) RetryAfterHint() time.Duration { return e.wait }

func TestObserverReportsRetryHintForKeyBearingTransportError(t *testing.T) {
	const wait = 50 * time.Millisecond
	f := newFake().sonarr4(v4)
	f.on(v4Series, func(http.ResponseWriter, *http.Request) error { return hintedKeyErr{wait} }, ans(200, v4, v4SeriesList))
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()))
	start := time.Now()
	got, err := c.Series(t.Context())
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantTitle(t, got, "Sonarr Four Show")
	wantRequests(t, f, join(detectV4, []string{v4Series, v4Series})...)
	if took := time.Since(start); took < wait {
		t.Errorf("the call took %v, want at least the %v the error asked for", took, wait)
	}
	a := w.attempts[2]
	if a.RetryAfter != wait || a.Wait != wait || a.Status != 0 {
		t.Errorf("the read's first attempt: RetryAfter %v Wait %v Status %d, want %v, %v and 0", a.RetryAfter, a.Wait, a.Status, wait, wait)
	}
	if a.Err == nil || strings.Contains(a.Err.Error(), testKeyText) {
		t.Errorf("the read's first attempt Err = %v, want the redacted failure", a.Err)
	}
}

// TestObserverRecordsCarryNoRequestURL pins that a transport failure reaches the
// observer as the error the read returns: a *url.Error your transport returns, whose
// URL holds a password and the key, prints in neither record, while its refusal stays
// reachable for errors.Is and httpclient.CauseOf names it.
func TestObserverRecordsCarryNoRequestURL(t *testing.T) {
	const raw = "http://user:pass@arr.test/api/v3/series?apikey=" + testKeyText
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	f := newFake().sonarr4(v4)
	f.on(v4Series, func(http.ResponseWriter, *http.Request) error { return &url.Error{Op: "Get", URL: raw, Err: refused} })
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()), WithMaxAttempts(1))
	if _, err := c.Series(t.Context()); err == nil {
		t.Fatal("Series succeeded, want the refusal")
	}
	if len(w.attempts) == 0 || len(w.outcomes) == 0 {
		t.Fatalf("%d attempts and %d outcomes reported, want the read's", len(w.attempts), len(w.outcomes))
	}
	records := map[string]error{"attempt": w.attempts[len(w.attempts)-1].Err, "outcome": w.outcomes[len(w.outcomes)-1].Err}
	for name, got := range records {
		if got == nil {
			t.Fatalf("%s error is nil, want the transport failure", name)
		}
		for _, needle := range []string{"arr.test", "pass", testKeyText} {
			if strings.Contains(got.Error(), needle) {
				t.Errorf("%s error = %q, holds %q", name, got, needle)
			}
		}
		if !errors.Is(got, syscall.ECONNREFUSED) {
			t.Errorf("%s error = %q, want the refusal reachable in its chain", name, got)
		}
		if cause := httpclient.CauseOf(got); cause != httpclient.CauseRefused {
			t.Errorf("%s cause = %v, want %v", name, cause, httpclient.CauseRefused)
		}
	}
}

// TestObserverProbeReportsItsAnswer pins that each detection probe reports as the
// outbound call it is, and that a probe whose answer was accepted carries no status,
// as httpclient.Do's own success does.
func TestObserverProbeReportsItsAnswer(t *testing.T) {
	f := newFake().sonarr5(v5)
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()))
	if _, err := c.Info(t.Context()); err != nil {
		t.Fatalf("Info: %v", err)
	}
	wantRequests(t, f, detectV5...)
	if want := []int{1, 1}; !slices.Equal(w.calls(), want) {
		t.Errorf("calls = %v attempts each, want one probe call per arm: %v", w.calls(), want)
	}
	for i, a := range w.attempts {
		if a.Err != nil || a.Status != 0 {
			t.Errorf("probe %d = %+v, want an accepted answer, which carries no status", i, a)
		}
	}
}

// TestObserverRetriedProbeReportsItsStatus pins that a probe arrapi retried is one
// call of two attempts, the first carrying the status and the error its answer came
// with and the wait before the retry. A read's detection retries a transient probe
// answer under the client's attempt budget, where Info sends each probe once.
func TestObserverRetriedProbeReportsItsStatus(t *testing.T) {
	f := newFake().sonarr4(v4)
	f.on("GET /api", ans(503, v4, ""), ans(200, v4, apiBody("v3")))
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()))

	if _, err := c.Series(t.Context()); err != nil {
		t.Fatalf("Series: %v", err)
	}
	wantRequests(t, f, join([]string{"GET /api"}, detectV4, []string{v4Series})...)
	if want := []int{2, 1, 1}; !slices.Equal(w.calls(), want) {
		t.Errorf("calls = %v attempts each, want the retried probe, the status probe and the read: %v", w.calls(), want)
	}
	if want := []int{1, 2, 1, 1}; !slices.Equal(w.numbers(), want) {
		t.Errorf("attempt numbers = %v, want %v", w.numbers(), want)
	}
	if a := w.attempts[0]; a.Status != http.StatusServiceUnavailable || a.Err == nil || a.Wait == 0 {
		t.Errorf("the probe's first attempt = %+v, want the 503, its error and the wait before the retry", a)
	}
	if o := w.outcomes[0]; o.Attempts != 2 || o.Err != nil {
		t.Errorf("the probe's outcome = %+v, want two attempts and no error: the retry answered", o)
	}
}

// TestObserverRefusedProbeReportsNoError pins the record of a probe arrapi refused
// after reading its answer: the checks run on an answer the probe accepted, so the
// call is reported as the success it was while the method fails.
func TestObserverRefusedProbeReportsNoError(t *testing.T) {
	f := newFake().sonarr4(v4)
	f.on("GET /api/v3/system/status", ans(200, v4, statusBody("Radarr", vRadarr)))
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()))

	_, err := c.Info(t.Context())
	wantUnsupported(t, err, arrapi.ReasonWrongApp)
	wantRequests(t, f, detectV4...)
	if want := []int{1, 1}; !slices.Equal(w.calls(), want) {
		t.Errorf("calls = %v attempts each, want one probe call per arm: %v", w.calls(), want)
	}
	for i, o := range w.outcomes {
		if o.Err != nil {
			t.Errorf("probe call %d outcome = %+v, want no error: the server answered it", i, o)
		}
	}
	for i, a := range w.attempts {
		if a.Err != nil || a.Status != 0 {
			t.Errorf("probe %d = %+v, want an accepted answer, which carries no status", i, a)
		}
	}
}

// TestObserverCallSendingNothingReportsNothing pins that a call ended before any
// request reports no Outcome at all, rather than one with no attempt.
func TestObserverCallSendingNothingReportsNothing(t *testing.T) {
	tests := []struct {
		call func(*testing.T, *fake, httpclient.Observer) error
		name string
	}{
		{
			name: "Check refuses the key",
			call: func(t *testing.T, f *fake, o httpclient.Observer) error {
				_, err := Check(t.Context(), fakeBase, masked.NewSecret("a+b"), checkOpts(f, o)...)
				return err
			},
		},
		{
			name: "Check refuses the URL",
			call: func(t *testing.T, f *fake, o httpclient.Observer) error {
				_, err := Check(t.Context(), "sonarr.test", testKey, checkOpts(f, o)...)
				return err
			},
		},
		{
			name: "a search refuses its argument",
			call: func(t *testing.T, f *fake, o httpclient.Observer) error {
				_, err := newClient(t, f, WithObserver(o)).SeasonReleases(t.Context(), SeasonRef{SeriesID: 0, Number: 1})
				return err
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			w := &watcher{}
			if err := tc.call(t, f, w.observer()); err == nil {
				t.Fatal("the call succeeded, want the refusal before any request")
			}
			if got := f.requests(); len(got) != 0 {
				t.Errorf("requests = %q, want none", got)
			}
			if len(w.attempts) != 0 || len(w.outcomes) != 0 {
				t.Errorf("records = %+v / %+v, want none: nothing was sent", w.attempts, w.outcomes)
			}
		})
	}
}

// TestObserverSentOnceCallsReportOneAttempt pins Outcome.Attempts of 1 for a command
// and for an interactive release search, both of which arrapi sends once and never
// retries, so neither is reported with no attempt at all.
func TestObserverSentOnceCallsReportOneAttempt(t *testing.T) {
	const (
		command = "POST /api/v3/command"
		release = "GET /api/v3/release"
	)
	tests := []struct {
		name  string
		route string
		call  func(*Client) error
	}{
		{
			name: "a command", route: command,
			call: func(c *Client) error { return c.RescanSeries(t.Context(), 7) },
		},
		{
			name: "an interactive search", route: release,
			call: func(c *Client) error {
				_, err := c.SeasonReleases(t.Context(), SeasonRef{SeriesID: 7, Number: 1})
				return err
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			// A 503 is the transient status a read would retry; neither of these is.
			f.on(tc.route, ans(503, v4, ""))
			w := &watcher{}
			c := newClient(t, f, WithObserver(w.observer()))
			if err := tc.call(c); err == nil {
				t.Fatal("the call succeeded, want the 503")
			}
			if n := count(f, tc.route); n != 1 {
				t.Errorf("%s sent %d times, want once", tc.route, n)
			}
			o := w.lastOutcome(t)
			if o.Attempts != 1 || o.Err == nil {
				t.Errorf("outcome = %+v, want one attempt and the call's error", o)
			}
			last := w.attempts[len(w.attempts)-1]
			if last.Number != 1 || last.Status != http.StatusServiceUnavailable || last.Wait != 0 {
				t.Errorf("attempt = %+v, want attempt 1, a 503 and no wait", last)
			}
		})
	}
}

func TestObserverErrorsOmitFailedDialHostAndRedactEchoedKey(t *testing.T) {
	tests := []struct {
		name    string
		step    step
		carry   string
		message string // the redacted message both records' *StatusError hold; "" for none
	}{
		{name: "a failed dial renders no URL", step: dialFails, carry: "sonarr.test"},
		{
			name:    "an echoed key is redacted",
			step:    ans(400, v4, `{"message":"unknown api key `+testKeyText+`"}`),
			carry:   testKeyText,
			message: "unknown api key [redacted]",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			f.on(v4Series, tc.step)
			w := &watcher{}
			c := newClient(t, f, WithObserver(w.observer()), WithMaxAttempts(1))
			if _, err := c.Series(t.Context()); err == nil {
				t.Fatal("Series succeeded, want the scripted failure")
			}
			if len(w.attempts) == 0 {
				t.Fatal("no attempt was reported")
			}
			for _, a := range w.attempts {
				if a.Err != nil && strings.Contains(a.Err.Error(), tc.carry) {
					t.Errorf("attempt error = %q, want no %q", a.Err, tc.carry)
				}
			}
			for _, o := range w.outcomes {
				if o.Err != nil && strings.Contains(o.Err.Error(), tc.carry) {
					t.Errorf("outcome error = %q, want no %q", o.Err, tc.carry)
				}
			}
			last, o := w.attempts[len(w.attempts)-1], w.lastOutcome(t)
			if last.Err == nil || o.Err == nil {
				t.Fatalf("the read's last attempt and outcome carry %v and %v, want its failure", last.Err, o.Err)
			}
			for _, e := range []error{last.Err, o.Err} {
				se, ok := errors.AsType[*arrapi.StatusError](e)
				if ok != (tc.message != "") {
					t.Fatalf("errors.As(%v, *StatusError) = %v, want %v", e, ok, tc.message != "")
				}
				if ok && (se.Message != tc.message || !strings.Contains(se.Body, tc.message) || strings.Contains(se.Message+se.Body, tc.carry)) {
					t.Errorf("a record's StatusError: Message %q, Body %q; want %q in both and no %q", se.Message, se.Body, tc.message, tc.carry)
				}
			}
		})
	}
}

func TestObserverReadsTheCommandVerdict(t *testing.T) {
	f := newFake().sonarr4(v4)
	w := &watcher{}
	d := &refusingDialer{}
	// The command's own detection answers first and trips the dialer on its last
	// probe, so the refused dial the records carry is the command's.
	f.on("GET /api/v3/system/status", then(func() { d.refuse.Store(true) }, ans(200, v4, statusBody("Sonarr", v4))))
	c := liveClient(t, f, WithHTTPClient(d.client()), WithObserver(w.observer()))
	if err := c.RescanSeries(t.Context(), 7); !errors.Is(err, arrapi.ErrCommandNotSent) {
		t.Fatalf("RescanSeries = %v, want ErrCommandNotSent", err)
	}
	if len(w.attempts) == 0 {
		t.Fatal("no attempt was reported")
	}
	last := w.attempts[len(w.attempts)-1]
	if !errors.Is(last.Err, arrapi.ErrCommandNotSent) {
		t.Errorf("Attempt.Err = %v, want ErrCommandNotSent", last.Err)
	}
	if last.Cause != httpclient.CauseRefused {
		t.Errorf("Attempt.Cause = %v, want CauseRefused", last.Cause)
	}
	if o := w.lastOutcome(t); !errors.Is(o.Err, arrapi.ErrCommandNotSent) {
		t.Errorf("Outcome.Err = %v, want ErrCommandNotSent", o.Err)
	}
}

func TestObserverReportsTheBlockedV5Probe(t *testing.T) {
	blocked := func(e error) bool {
		se, ok := errors.AsType[*arrapi.StatusError](e)
		return ok && se.Code == http.StatusNotFound && se.Path == "/api/v5/system/status"
	}
	for name, tc := range map[string]struct {
		hidden   bool
		requests []string
	}{
		"announced":       {false, detectV5},
		"API root hidden": {true, []string{"GET /api", "GET /api/v5/system/status", "GET /api/v3/system/status"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr5(v5)
			if tc.hidden {
				f.on("GET /api", ans(404, v5, ""))
			}
			f.on("GET /api/v5/system/status", ans(404, v5, ""))
			w := &watcher{}
			_, err := newClient(t, f, WithObserver(w.observer())).Info(t.Context())
			wantUnsupported(t, err, arrapi.ReasonV5Unreachable)
			wantRequests(t, f, tc.requests...)
			if ue, _ := errors.AsType[*arrapi.UnsupportedAPIError](err); ue.Err != nil {
				t.Errorf("UnsupportedAPIError.Err = %v, want nil", ue.Err)
			}
			if !slices.ContainsFunc(w.attempts, func(a httpclient.Attempt) bool { return blocked(a.Err) }) {
				t.Errorf("no attempt reports the v5 status probe's 404: %+v", w.attempts)
			}
			if !slices.ContainsFunc(w.outcomes, func(o httpclient.Outcome) bool { return blocked(o.Err) }) {
				t.Errorf("no outcome reports the v5 status probe's 404: %+v", w.outcomes)
			}
		})
	}
}

func TestDetectEndsOnA404FromAnotherVersion(t *testing.T) {
	for name, hidden := range map[string]bool{"announced": false, "API root hidden": true} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr5(v5)
			if hidden {
				f.on("GET /api", ans(404, v5, ""))
			}
			f.on("GET /api/v5/system/status", ans(404, v4, ""))
			_, err := newClient(t, f).Info(t.Context())
			if _, ok := errors.AsType[*arrapi.ServerChangedError](err); !ok {
				t.Fatalf("err = %v, want a *arrapi.ServerChangedError", err)
			}
			wantRequests(t, f, "GET /api", "GET /api/v5/system/status")
		})
	}
}

func TestObserverRecordsCarryTheAttemptTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake().sonarr4(v4)
		w := &watcher{}
		c := newClient(t, f, WithHTTPClient(&http.Client{Transport: stallingBody{f: f, route: v4Series}}), WithMaxAttempts(1), WithTimeout(10*time.Millisecond), WithObserver(w.observer()))
		if _, err := c.Series(t.Context()); !httpclient.IsAttemptTimeout(err) {
			t.Fatalf("Series = %v, want the attempt-timeout mark", err)
		}
		a, o := w.attempts[len(w.attempts)-1], w.lastOutcome(t)
		for what, err := range map[string]error{"Attempt.Err": a.Err, "Outcome.Err": o.Err} {
			if !httpclient.IsAttemptTimeout(err) {
				t.Errorf("%s = %v, want the attempt-timeout mark", what, err)
			}
		}
	})
}
