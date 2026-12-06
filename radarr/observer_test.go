package radarr

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/arrapi/v3"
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

// TestObserverNumbersAttemptsPerArrapiCall pins that a read arrapi retried is one
// call of two attempts, numbered within it, after the two probe calls of its
// detection, and that an observer on the caller's own transport still sees each HTTP
// try as a call of its own.
func TestObserverNumbersAttemptsPerArrapiCall(t *testing.T) {
	f := newFake().radarr(vRadarr)
	f.on(movies, ans(503, vRadarr, ""), ans(200, vRadarr, movieList))
	arr, tr := &watcher{}, &watcher{}
	// MaxAttempts -1 is httpclient's try-once, so only arrapi's loop retries.
	caller := &http.Client{Transport: httpclient.NewRetryRoundTripper(f, httpclient.TransportConfig{
		Observer: tr.observer(), MaxAttempts: -1,
	})}
	c := newClient(t, f, WithHTTPClient(caller), WithObserver(arr.observer()))

	got, err := c.Movies(t.Context())
	if err != nil {
		t.Fatalf("Movies: %v", err)
	}
	wantTitle(t, got, "Radarr Movie")
	wantRequests(t, f, join(detectRadarr, []string{movies, movies})...)

	if want := []int{1, 1, 2}; !slices.Equal(arr.calls(), want) {
		t.Errorf("arrapi calls = %v attempts each, want %v", arr.calls(), want)
	}
	if want := []int{1, 1, 1, 2}; !slices.Equal(arr.numbers(), want) {
		t.Errorf("arrapi attempt numbers = %v, want %v", arr.numbers(), want)
	}
	if want := []int{1, 1, 1, 1}; !slices.Equal(tr.numbers(), want) {
		t.Errorf("transport attempt numbers = %v, want one try each: %v", tr.numbers(), want)
	}
	if a := arr.attempts[2]; a.Status != http.StatusServiceUnavailable || a.Err == nil || a.Wait == 0 {
		t.Errorf("the read's first attempt = %+v, want a 503, its error and the wait before the retry", a)
	}
	// A succeeded attempt carries no status, as httpclient.Do's own does.
	if a := arr.attempts[3]; a.Status != 0 || a.Err != nil || a.Wait != 0 {
		t.Errorf("the read's second attempt = %+v, want no status, no error and no wait", a)
	}
}

// TestObserverSentOnceCallReportsOneAttempt pins Outcome.Attempts of 1 for a command,
// which arrapi sends once and never retries.
func TestObserverSentOnceCallReportsOneAttempt(t *testing.T) {
	f := newFake().radarr(vRadarr)
	f.on(command, ans(503, vRadarr, ""))
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()))
	if err := c.RescanMovie(t.Context(), 7); err == nil {
		t.Fatal("RescanMovie succeeded, want the 503")
	}
	if want := []int{1, 1, 1}; !slices.Equal(w.calls(), want) {
		t.Errorf("calls = %v attempts each, want %v", w.calls(), want)
	}
	last := w.attempts[len(w.attempts)-1]
	if last.Number != 1 || last.Status != http.StatusServiceUnavailable || last.Wait != 0 {
		t.Errorf("attempt = %+v, want attempt 1, a 503 and no wait", last)
	}
}

// TestObserverNeverRendersTheKey pins that a key the server echoes in an error body
// does not reach the observer.
func TestObserverNeverRendersTheKey(t *testing.T) {
	f := newFake().radarr(vRadarr)
	f.on(movies, ans(400, vRadarr, `{"message":"unknown api key `+string(testKey)+`"}`))
	w := &watcher{}
	c := newClient(t, f, WithObserver(w.observer()), WithMaxAttempts(1))
	if _, err := c.Movies(t.Context()); err == nil {
		t.Fatal("Movies succeeded, want the 400")
	}
	for _, a := range w.attempts {
		if a.Err != nil && strings.Contains(a.Err.Error(), string(testKey)) {
			t.Errorf("attempt error = %q, want no key", a.Err)
		}
	}
	for _, o := range w.outcomes {
		if o.Err != nil && strings.Contains(o.Err.Error(), string(testKey)) {
			t.Errorf("outcome error = %q, want no key", o.Err)
		}
	}
}

// TestObserverReadsTheCommandVerdict pins that a command's verdict reaches an
// observer's records: httpclient.LogSafeError keeps every branch of the join, so the
// last Attempt.Err and the Outcome.Err both answer errors.Is, while Attempt.Cause
// still names the refused connection. No record field carries it.
func TestObserverReadsTheCommandVerdict(t *testing.T) {
	f := newFake().radarr(vRadarr)
	w := &watcher{}
	d := &refusingDialer{}
	// The command's own detection answers first and trips the dialer on its last
	// probe, so the refused dial the records carry is the command's.
	f.on("GET /api/v3/system/status", then(func() { d.refuse.Store(true) }, ans(200, vRadarr, statusBody("Radarr", vRadarr))))
	c := liveClient(t, f, WithHTTPClient(d.client()), WithObserver(w.observer()))
	if err := c.RescanMovie(t.Context(), 7); !errors.Is(err, arrapi.ErrCommandNotSent) {
		t.Fatalf("RescanMovie = %v, want ErrCommandNotSent", err)
	}
	if len(w.attempts) == 0 || len(w.outcomes) == 0 {
		t.Fatal("the command reported no attempt or no outcome")
	}
	last := w.attempts[len(w.attempts)-1]
	if !errors.Is(last.Err, arrapi.ErrCommandNotSent) {
		t.Errorf("Attempt.Err = %v, want ErrCommandNotSent", last.Err)
	}
	if last.Cause != httpclient.CauseRefused {
		t.Errorf("Attempt.Cause = %v, want CauseRefused, which the join keeps reachable", last.Cause)
	}
	if o := w.outcomes[len(w.outcomes)-1]; !errors.Is(o.Err, arrapi.ErrCommandNotSent) {
		t.Errorf("Outcome.Err = %v, want ErrCommandNotSent", o.Err)
	}
}
