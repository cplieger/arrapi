package detect

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/arrapi/v3/internal/transport"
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

// waits is the Wait of each attempt reported, in order.
func (w *watcher) waits() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]time.Duration, 0, len(w.attempts))
	for _, a := range w.attempts {
		out = append(out, a.Wait)
	}
	return out
}

// watched runs one scripted call with an observer and returns what it reported.
func watched(ctx context.Context, b budget, d *transport.Detection, ran bool, s *script, m *mover) (*watcher, error) {
	w := &watcher{}
	b.obs = w.observer()
	return w, loop(ctx, b, d, ran, s.send, m)
}

func watchBudget(attempts int) budget {
	return budget{logger: slog.New(slog.DiscardHandler), app: arrapi.AppSonarr, base: time.Second, attempts: attempts}
}

// TestObserverPairsEveryCall walks the paths the attempt loop can end on and pins
// that each reports one attempt per pass, numbered from 1 within the call, and one
// outcome whose Attempts is how many attempts were reported. The call's last attempt
// carries no wait on every one of them, as httpclient.Do's does.
func TestObserverPairsEveryCall(t *testing.T) {
	own, inst, fromRun := loopDetections()
	runErr := errors.New("detection failed")
	refused := changedErr("5.0.0.1")
	tests := []struct {
		name        string
		accept      func(*transport.Detection) error
		runErr      error
		installed   []*transport.Detection
		results     []transport.Result
		wantNumbers []int
		attempts    int
		ran         bool
		mutation    bool
		probe       bool
	}{
		{
			name: "an accepted read", attempts: 3,
			results: []transport.Result{rOK()}, wantNumbers: []int{1},
		},
		{
			name: "a command sent once", mutation: true, ran: true, attempts: 3,
			results: []transport.Result{rHeadered(503, transport.NextDone)}, wantNumbers: []int{1},
		},
		{
			name: "a retry then a success", attempts: 3,
			results: []transport.Result{rHeadered(503, transport.NextRetry), rOK()}, wantNumbers: []int{1, 2},
		},
		{
			name: "the attempt budget exhausted", attempts: 3,
			results: []transport.Result{rHeadered(503, transport.NextRetry)}, wantNumbers: []int{1, 2, 3},
		},
		{
			name: "a probe retried", probe: true, attempts: 3,
			results: []transport.Result{rHeadered(502, transport.NextRetry), rOK()}, wantNumbers: []int{1, 2},
		},
		{
			name: "a self-marked retry after a run", ran: true, attempts: 3,
			results: []transport.Result{rHeaderless(2), rOK()}, wantNumbers: []int{1, 2},
		},
		{
			name: "a move that runs a detection", attempts: 3,
			results: []transport.Result{rHeaderless(2), rOK()}, wantNumbers: []int{1, 2},
		},
		{
			name: "a move that reuses an installed detection", attempts: 3, installed: []*transport.Detection{inst},
			results: []transport.Result{rChanged(), rOK()}, wantNumbers: []int{1, 2},
		},
		{
			name: "the detection bound ends the call", ran: true, attempts: 3,
			results: []transport.Result{rChanged()}, wantNumbers: []int{1},
		},
		{
			name: "a move whose run fails", attempts: 3, runErr: runErr,
			results: []transport.Result{rHeaderless(2)}, wantNumbers: []int{1},
		},
		{
			name: "a move a pinned read refuses", attempts: 3, installed: []*transport.Detection{inst},
			accept:  func(*transport.Detection) error { return refused },
			results: []transport.Result{rChanged()}, wantNumbers: []int{1},
		},
		{
			name: "the budget exhausted on a move", attempts: 2,
			results: []transport.Result{rHeaderless(2), rHeaderless(5)}, wantNumbers: []int{1, 2},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &script{results: slices.Clone(tc.results), start: time.Now()}
				m := &scriptedMover{installed: slices.Clone(tc.installed), fromRun: fromRun, runErr: tc.runErr, start: s.start}
				var d *transport.Detection
				var mv *mover
				if !tc.probe {
					d = own
				}
				if !tc.probe && !tc.mutation {
					mv = m.mover()
					mv.accept = tc.accept
				}
				w, _ := watched(t.Context(), watchBudget(tc.attempts), d, tc.ran, s, mv)
				if s.overflow {
					t.Fatalf("the loop did not end after %d attempts: %q", maxPasses, s.sentOn)
				}
				if got := w.numbers(); !slices.Equal(got, tc.wantNumbers) {
					t.Errorf("attempt numbers = %v, want %v", got, tc.wantNumbers)
				}
				if len(s.sentOn) != len(tc.wantNumbers) {
					t.Errorf("%d attempts sent (%q) but %d reported", len(s.sentOn), s.sentOn, len(tc.wantNumbers))
				}
				if len(w.outcomes) != 1 {
					t.Fatalf("outcomes = %v, want one", w.outcomes)
				}
				if w.outcomes[0].Attempts != len(tc.wantNumbers) {
					t.Errorf("Outcome.Attempts = %d, want %d", w.outcomes[0].Attempts, len(tc.wantNumbers))
				}
				if last := w.attempts[len(w.attempts)-1]; last.Wait != 0 {
					t.Errorf("the last attempt's Wait = %v, want none: the call ended on it", last.Wait)
				}
				for _, a := range w.attempts {
					if a.Start.IsZero() {
						t.Errorf("attempt %d has no Start", a.Number)
					}
				}
			})
		})
	}
}

// TestObserverReportsARefusedSend pins what a read reports for a pass the send check
// refused before the request left the client: an attempt, as httpclient.Do reports a
// function that failed before sending, and no spend against the attempt budget, so
// Outcome.Attempts can be higher than the budget while the sends stay under it.
func TestObserverReportsARefusedSend(t *testing.T) {
	own, inst, fromRun := loopDetections()
	s := &script{results: []transport.Result{rRefused(""), rOK()}, start: time.Now()}
	m := &scriptedMover{installed: []*transport.Detection{inst}, fromRun: fromRun, start: s.start}
	w, err := watched(t.Context(), watchBudget(1), own, false, s, m.mover())
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got := w.numbers(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("attempt numbers = %v, want [1 2]: the refused pass is an attempt too", got)
	}
	if s.sends != 1 {
		t.Errorf("attempts sent = %d, want one: the refused attempt never left the client", s.sends)
	}
	if len(w.outcomes) != 1 {
		t.Fatalf("outcomes = %+v, want one", w.outcomes)
	}
	if w.outcomes[0].Attempts != 2 {
		t.Errorf("Outcome.Attempts = %d, want 2 on a budget of 1", w.outcomes[0].Attempts)
	}
}

// TestObserverOutcomeErr pins that the outcome carries the error the call returned,
// and nil when it succeeded.
func TestObserverOutcomeErr(t *testing.T) {
	own, _, fromRun := loopDetections()
	failed := rHeadered(503, transport.NextRetry)
	t.Run("a success", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &script{results: []transport.Result{failed, rOK()}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, start: s.start}
			w, err := watched(t.Context(), watchBudget(3), own, false, s, m.mover())
			if err != nil || w.outcomes[0].Err != nil {
				t.Errorf("call err = %v, Outcome.Err = %v; want both nil", err, w.outcomes[0].Err)
			}
		})
	})
	t.Run("a failure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &script{results: []transport.Result{failed}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, start: s.start}
			w, err := watched(t.Context(), watchBudget(2), own, false, s, m.mover())
			if err == nil || w.outcomes[0].Err != err {
				t.Errorf("Outcome.Err = %v, want the call's error %v", w.outcomes[0].Err, err)
			}
		})
	})
}

// TestObserverWaits pins Attempt.Wait as the sleep arrapi starts before its next
// attempt, zero on a call's last, and kept by an attempt whose wait a context cut
// short.
func TestObserverWaits(t *testing.T) {
	own, inst, fromRun := loopDetections()
	rateLimited := func() transport.Result {
		r := rHeadered(429, transport.NextRetry)
		r.Err = statusErr(429, 2*time.Second)
		return r
	}
	t.Run("the Retry-After of the attempt it follows", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &script{results: []transport.Result{rateLimited(), rOK()}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, start: s.start}
			w, err := watched(t.Context(), watchBudget(3), own, false, s, m.mover())
			want := []time.Duration{2 * time.Second, 0}
			if got := w.waits(); err != nil || !slices.Equal(got, want) {
				t.Errorf("waits = %v (%v), want %v", got, err, want)
			}
		})
	})
	t.Run("zero before a move onto another detection", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &script{results: []transport.Result{rChanged(), rOK()}, start: time.Now()}
			m := &scriptedMover{installed: []*transport.Detection{inst}, fromRun: fromRun, start: s.start}
			w, err := watched(t.Context(), watchBudget(3), own, false, s, m.mover())
			want := []time.Duration{0, 0}
			if got := w.waits(); err != nil || !slices.Equal(got, want) {
				t.Errorf("waits = %v (%v), want %v", got, err, want)
			}
		})
	})
	t.Run("kept by the attempt a context cut short", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			s := &script{results: []transport.Result{rateLimited(), rOK()}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, start: s.start}
			w, err := watched(ctx, watchBudget(3), own, false, s, m.mover())
			want := []time.Duration{2 * time.Second}
			if got := w.waits(); !slices.Equal(got, want) {
				t.Errorf("waits = %v, want %v", got, want)
			}
			if !errors.Is(err, context.DeadlineExceeded) || w.outcomes[0].Err != err || w.outcomes[0].Attempts != 1 {
				t.Errorf("call err = %v, outcome = %+v; want the context's error after one attempt", err, w.outcomes[0])
			}
		})
	})
	t.Run("zero on the last attempt when a failed detection followed its wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			runErr := errors.New("detection failed")
			s := &script{results: []transport.Result{rHeaderless(2)}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, runErr: runErr, start: s.start}
			start := time.Now()
			w, err := watched(t.Context(), watchBudget(3), own, false, s, m.mover())
			if !errors.Is(err, runErr) {
				t.Fatalf("call err = %v, want the detection run's error", err)
			}
			if time.Since(start) == 0 {
				t.Error("the call slept no time, want the wait it took before the move")
			}
			if got := w.waits(); !slices.Equal(got, []time.Duration{0}) {
				t.Errorf("waits = %v, want [0]: no attempt followed that wait", got)
			}
		})
	})
	t.Run("zero when the context had already ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		s := &script{results: []transport.Result{rateLimited(), rOK()}, start: time.Now()}
		m := &scriptedMover{fromRun: fromRun, start: s.start}
		w, err := watched(ctx, watchBudget(3), own, false, s, m.mover())
		if got := w.waits(); !slices.Equal(got, []time.Duration{0}) {
			t.Errorf("waits = %v, want [0]", got)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("call err = %v, want ctx.Err()", err)
		}
	})
}

// TestObserverCarriesTheAnswer pins that an attempt reports the status and capped
// Retry-After its error carries, and zero for both when it succeeded, which is what
// httpclient.Do reports from the error its function returned. Cause is
// httpclient.CauseOf of the reported error.
func TestObserverCarriesTheAnswer(t *testing.T) {
	own, _, fromRun := loopDetections()
	timeout := &url.Error{Op: "Get", URL: "http://arr.test/api/v3/series", Err: context.DeadlineExceeded}
	tests := []struct {
		name           string
		result         transport.Result
		wantStatus     int
		wantRetryAfter time.Duration
		wantCause      httpclient.Cause
	}{
		{
			name:   "an accepted answer carries no status, as Do's own success does",
			result: transport.Result{Verdict: transport.VerdictAccept, Next: transport.NextDone, Sent: true},
		},
		{
			name:   "an attributed 404 to a by-id read is not a failure either",
			result: transport.Result{Verdict: transport.VerdictAbsent, Next: transport.NextDone, Sent: true},
		},
		{
			name: "a rate limit", wantStatus: http.StatusTooManyRequests, wantRetryAfter: 30 * time.Second,
			result: transport.Result{
				Err: statusErr(429, 30*time.Second), Verdict: transport.VerdictStatus,
				Next: transport.NextDone, Sent: true,
			},
		},
		{
			name: "a failure without a Retry-After", wantStatus: http.StatusServiceUnavailable,
			result: transport.Result{
				Err: statusErr(503, 0), Verdict: transport.VerdictStatus, Next: transport.NextDone, Sent: true,
			},
		},
		{
			name: "a transport error names its cause", wantCause: httpclient.CauseTimeout,
			result: transport.Result{Err: timeout, Verdict: transport.VerdictTransport, Next: transport.NextDone, Sent: true},
		},
		{
			name: "a refused send carries no answer",
			result: transport.Result{
				Err: changedErr("5.0.0.1"), Verdict: transport.VerdictRefused, Next: transport.NextDone,
			},
		},
		{
			name:           "a hint above the cap is capped, as Do caps every hint it reads",
			wantRetryAfter: httpclient.RetryAfterCap,
			result: transport.Result{
				Err:     hintErr{error: errors.New("slow down"), hint: 2 * httpclient.RetryAfterCap},
				Verdict: transport.VerdictStatus, Next: transport.NextDone, Sent: true,
			},
		},
		{
			name: "a negative hint reads as none",
			result: transport.Result{
				Err:     hintErr{error: errors.New("slow down"), hint: -time.Second},
				Verdict: transport.VerdictStatus, Next: transport.NextDone, Sent: true,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &script{results: []transport.Result{tc.result}, start: time.Now()}
			m := &scriptedMover{fromRun: fromRun, start: s.start}
			w, _ := watched(t.Context(), watchBudget(1), own, true, s, m.mover())
			if len(w.attempts) != 1 {
				t.Fatalf("attempts = %v, want one", w.attempts)
			}
			a := w.attempts[0]
			if a.Status != tc.wantStatus || a.RetryAfter != tc.wantRetryAfter || a.Cause != tc.wantCause {
				t.Errorf("status %d, Retry-After %v, cause %v; want %d, %v and %v",
					a.Status, a.RetryAfter, a.Cause, tc.wantStatus, tc.wantRetryAfter, tc.wantCause)
			}
		})
	}
}

// hintErr carries an uncapped Retry-After hint, which no arrapi error can: a
// *arrapi.StatusError's is clamped where it is built. Only another implementer of
// httpclient.RetryAfterHint could reach an attempt with one.
type hintErr struct {
	error
	hint time.Duration
}

func (e hintErr) RetryAfterHint() time.Duration { return e.hint }

// TestObserverFillsEveryRecordField is the census that holds arrapi's records to
// httpclient's own shape: a call scripted to fill every field of httpclient.Attempt
// and httpclient.Outcome leaves none of them zero across its records. A field either
// type gains, which is httpclient's owner's to add, stays zero here and fails this
// test, so the upgrade that brings it answers whether arrapi must fill it too.
func TestObserverFillsEveryRecordField(t *testing.T) {
	own, _, _ := loopDetections()
	// The 429 fills Status, RetryAfter and the Wait before the retry; the timeout
	// after it fills Cause, which no status answer carries.
	results := []transport.Result{
		{
			Err: statusErr(429, 30*time.Second), Verdict: transport.VerdictStatus,
			Next: transport.NextRetry, Sent: true,
		},
		{
			Err:     &url.Error{Op: "Get", URL: base + series, Err: context.DeadlineExceeded},
			Verdict: transport.VerdictTransport, Next: transport.NextDone, Sent: true,
		},
	}
	send := func(context.Context, *transport.Detection) transport.Result {
		// The attempt takes time, so its Duration is not zero.
		time.Sleep(time.Millisecond)
		r := results[0]
		if len(results) > 1 {
			results = results[1:]
		}
		return r
	}
	synctest.Test(t, func(t *testing.T) {
		w := &watcher{}
		b := watchBudget(2)
		b.obs = w.observer()
		if err := loop(t.Context(), b, own, true, send, nil); err == nil {
			t.Fatal("the call succeeded, want the timeout")
		}
		if len(w.attempts) != 2 || len(w.outcomes) != 1 {
			t.Fatalf("records = %+v / %+v, want two attempts and one outcome", w.attempts, w.outcomes)
		}
		if got := unfilled(w.attempts); len(got) != 0 {
			t.Errorf("httpclient.Attempt fields zero in every record: %v; want each one filled", got)
		}
		if got := unfilled(w.outcomes); len(got) != 0 {
			t.Errorf("httpclient.Outcome fields zero in every record: %v; want each one filled", got)
		}
	})
}

// unfilled names the fields of T that are zero in every one of records.
func unfilled[T any](records []T) []string {
	var out []string
	typ := reflect.TypeFor[T]()
	for i := range typ.NumField() {
		filled := false
		for _, rec := range records {
			filled = filled || !reflect.ValueOf(rec).Field(i).IsZero()
		}
		if !filled {
			out = append(out, typ.Field(i).Name)
		}
	}
	return out
}

// TestObserverRedactsTheRequestURL pins that an attempt's and an outcome's error have
// passed through httpclient.LogSafeError, so a *url.Error's raw request URL, which a
// transport failure carries, never reaches the observer, while the failure stays
// reportable: its cause is reachable for errors.Is and httpclient.CauseOf names it.
func TestObserverRedactsTheRequestURL(t *testing.T) {
	own, _, fromRun := loopDetections()
	const raw = "http://user:pass@arr.test/api/v3/series?apikey=" + string(testKey)
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	failed := transport.Result{
		Err:     &url.Error{Op: "Get", URL: raw, Err: refused},
		Verdict: transport.VerdictTransport, Next: transport.NextDone, Sent: true,
	}
	s := &script{results: []transport.Result{failed}, start: time.Now()}
	m := &scriptedMover{fromRun: fromRun, start: s.start}
	w, err := watched(t.Context(), watchBudget(1), own, true, s, m.mover())
	if err == nil {
		t.Fatal("the call succeeded, want the attempt's error")
	}
	for name, got := range map[string]error{"attempt": w.attempts[0].Err, "outcome": w.outcomes[0].Err} {
		if got == nil {
			t.Fatalf("%s error is nil, want the transport failure", name)
		}
		if strings.Contains(got.Error(), "arr.test") || strings.Contains(got.Error(), string(testKey)) {
			t.Errorf("%s error = %q, want no URL and no key", name, got)
		}
		if !errors.Is(got, syscall.ECONNREFUSED) {
			t.Errorf("%s error = %q, want the refusal reachable in its chain", name, got)
		}
		if c := httpclient.CauseOf(got); c != httpclient.CauseRefused {
			t.Errorf("%s cause = %v, want %v", name, c, httpclient.CauseRefused)
		}
	}
	if c := w.attempts[0].Cause; c != httpclient.CauseRefused {
		t.Errorf("attempt Cause = %v, want %v", c, httpclient.CauseRefused)
	}
}

// TestObserverNilFuncIsSkipped pins that an Observer with one func set reports
// through it alone, and that the zero Observer reports nothing.
func TestObserverNilFuncIsSkipped(t *testing.T) {
	own, _, fromRun := loopDetections()
	run := func(t *testing.T, obs httpclient.Observer) {
		t.Helper()
		s := &script{results: []transport.Result{rHeadered(503, transport.NextRetry), rOK()}, start: time.Now()}
		m := &scriptedMover{fromRun: fromRun, start: s.start}
		b := watchBudget(3)
		b.base, b.obs = time.Millisecond, obs
		if err := loop(t.Context(), b, own, false, s.send, m.mover()); err != nil {
			t.Fatalf("call: %v", err)
		}
		if len(s.sentOn) != 2 {
			t.Fatalf("attempts sent = %q, want two", s.sentOn)
		}
	}
	t.Run("the outcome alone", func(t *testing.T) {
		var got []httpclient.Outcome
		run(t, httpclient.Observer{Outcome: func(o httpclient.Outcome) { got = append(got, o) }})
		if len(got) != 1 || got[0].Attempts != 2 {
			t.Errorf("outcomes = %v, want one of two attempts", got)
		}
	})
	t.Run("the attempts alone", func(t *testing.T) {
		var got []httpclient.Attempt
		run(t, httpclient.Observer{Attempt: func(a httpclient.Attempt) { got = append(got, a) }})
		if len(got) != 2 {
			t.Errorf("attempts = %v, want two", got)
		}
	})
	t.Run("the zero Observer", func(t *testing.T) { run(t, httpclient.Observer{}) })
}
