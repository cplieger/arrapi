package transport_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

type keyedErr struct {
	key     string
	timeout bool
	hint    time.Duration
}

func (e *keyedErr) Error() string                 { return "upstream refused key " + e.key }
func (e *keyedErr) Timeout() bool                 { return e.timeout }
func (*keyedErr) Temporary() bool                 { return false }
func (e *keyedErr) RetryAfterHint() time.Duration { return e.hint }

// keyedTransient is a keyedErr that says it is worth another attempt.
type keyedTransient struct{ keyedErr }

func (*keyedTransient) IsTransient() bool { return true }

type factsOver struct {
	keyedTransient
	inner error
}

func (e *factsOver) Unwrap() error { return e.inner }

func innerDoError(t *testing.T, cause error) error {
	t.Helper()
	inner := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, cause })}
	resp, err := inner.Get("http://inner.invalid/")
	if err == nil {
		resp.Body.Close()
		t.Fatal("the inner client answered")
	}
	if _, ok := errors.AsType[*url.Error](err); !ok {
		t.Fatalf("inner Do error %T, want a *url.Error", err)
	}
	return err
}

// failingBody is an accepted answer's body whose read fails with err.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }
func (failingBody) Close() error               { return nil }

// rawFactsClient answers the status probe as Sonarr 4 and every other request with
// fail: a Do error, or with body set, a 200 whose body read fails with it.
func rawFactsClient(t *testing.T, fail error, body bool, cfg transport.Config) (*transport.Client, *transport.Detection) {
	t.Helper()
	cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		h := http.Header{"X-Application-Version": {v4}}
		switch {
		case req.URL.Path == "/api/v3/system/status":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(`{"appName":"Sonarr","version":"` + v4 + `"}`)), Request: req}, nil
		case body:
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: failingBody{fail}, Request: req}, nil
		}
		return nil, fail
	})}
	c := newClient(t, "http://sonarr:8989", cfg)
	r := transport.NewProbeRun()
	var status struct{ AppName string }
	meta, res := c.Probe(t.Context(), r, "/api/v3/system/status", "/api/v3/system/status", &status)
	epoch, ok := r.Anchor()
	if res.Err != nil || !ok {
		t.Fatalf("detection probe: %v (anchored %v)", res.Err, ok)
	}
	d := &transport.Detection{Identity: transport.Identity{App: "Sonarr", AppVersion: meta.AppVersion}, Epoch: epoch, API: arrapi.APIv3}
	c.Install(d)
	return c, d
}

func TestFailureFactsSurviveKeyRedaction(t *testing.T) {
	for name, tc := range map[string]struct {
		err        error
		next       transport.Next
		retryAfter time.Duration
		cause      httpclient.Cause
	}{
		"facts above a second client's error": {
			&factsOver{keyedTransient{keyedErr{key: testKeyText, timeout: true, hint: 5 * time.Second}}, innerDoError(t, errors.New("inner refused"))},
			transport.NextRetry, 5 * time.Second, httpclient.CauseTimeout,
		},
		"a verdict and a wait above a second client's error": {
			&factsOver{keyedTransient{keyedErr{key: testKeyText, hint: 4 * time.Second}}, innerDoError(t, &keyedErr{key: testKeyText, hint: 9 * time.Second})},
			transport.NextRetry, 4 * time.Second, httpclient.CauseUnknown,
		},
		"a second client's hang-up": {innerDoError(t, io.EOF), transport.NextRetry, 0, httpclient.CauseReset},
		"a timeout deep under a second client's error": {
			fmt.Errorf("proxy hop: %w", innerDoError(t, fmt.Errorf("dial: %w", &keyedErr{key: testKeyText, timeout: true}))),
			transport.NextRetry, 0, httpclient.CauseTimeout,
		},
		"a transient error":     {&keyedTransient{keyedErr{key: testKeyText}}, transport.NextRetry, 0, httpclient.CauseUnknown},
		"a terminal error":      {&keyedErr{key: testKeyText}, transport.NextDone, 0, httpclient.CauseUnknown},
		"a hint":                {&keyedTransient{keyedErr{key: testKeyText, hint: 5 * time.Second}}, transport.NextRetry, 5 * time.Second, httpclient.CauseUnknown},
		"a hint above the cap":  {&keyedTransient{keyedErr{key: testKeyText, hint: 2 * httpclient.RetryAfterCap}}, transport.NextRetry, httpclient.RetryAfterCap, httpclient.CauseUnknown},
		"a negative hint":       {&keyedTransient{keyedErr{key: testKeyText, hint: -time.Second}}, transport.NextRetry, 0, httpclient.CauseUnknown},
		"a key-bearing timeout": {&keyedErr{key: testKeyText, timeout: true}, transport.NextRetry, 0, httpclient.CauseTimeout},
		"a wrapped timeout":     {fmt.Errorf("proxy hop: %w", &keyedErr{key: testKeyText, timeout: true}), transport.NextRetry, 0, httpclient.CauseTimeout},
	} {
		for _, body := range []bool{false, true} {
			t.Run(name+map[bool]string{false: " on Do", true: " on the body read"}[body], func(t *testing.T) {
				c, d := rawFactsClient(t, tc.err, body, transport.Config{})
				var out any
				r := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
				if r.Verdict != transport.VerdictTransport || r.Next != tc.next {
					t.Errorf("verdict %v next %v, want VerdictTransport and %v", r.Verdict, r.Next, tc.next)
				}
				if r.RetryAfter != tc.retryAfter || r.Cause != tc.cause || r.Status != 0 {
					t.Errorf("RetryAfter %v Cause %v Status %d, want %v, %v and 0", r.RetryAfter, r.Cause, r.Status, tc.retryAfter, tc.cause)
				}
				if strings.Contains(r.Err.Error(), testKeyText) {
					t.Errorf("Err = %q, holds the key", r.Err)
				}
				if got, transient := httpclient.CauseOf(r.Err), httpclient.IsTransient(r.Err); got != tc.cause || transient != (tc.next == transport.NextRetry) {
					t.Errorf("Err's cause %v transient %v, want %v and %v", got, transient, tc.cause, tc.next == transport.NextRetry)
				}
			})
		}
	}
}

// TestAttemptTimeoutMarksBothChains pins the one attempt-timeout decision: under a
// live caller the expired attempt is retried and its public error is marked; once the
// caller's own deadline has passed it is not.
func TestAttemptTimeoutMarksBothChains(t *testing.T) {
	block := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	c := newClient(t, "http://sonarr:8989", transport.Config{HTTPClient: &http.Client{Transport: block}, Timeout: 10 * time.Millisecond})
	var out any
	r := c.GetJSON(t.Context(), &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
	if r.Next != transport.NextRetry || r.Cause != httpclient.CauseTimeout || !httpclient.IsAttemptTimeout(r.Err) {
		t.Errorf("live caller: next %v cause %v marked %v, want NextRetry, timeout and marked", r.Next, r.Cause, httpclient.IsAttemptTimeout(r.Err))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	c = newClient(t, "http://sonarr:8989", transport.Config{HTTPClient: &http.Client{Transport: block}, Timeout: time.Minute})
	r = c.GetJSON(ctx, &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
	if r.Next != transport.NextDone || httpclient.IsAttemptTimeout(r.Err) || !errors.Is(r.Err, context.DeadlineExceeded) {
		t.Errorf("expired caller: next %v marked %v err %v, want NextDone, unmarked and the deadline", r.Next, httpclient.IsAttemptTimeout(r.Err), r.Err)
	}
	transientAfter := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, &keyedTransient{keyedErr{key: testKeyText}}
	})
	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	c = newClient(t, "http://sonarr:8989", transport.Config{HTTPClient: &http.Client{Transport: transientAfter}, Timeout: time.Minute})
	r = c.GetJSON(ctx, &transport.Detection{}, "/api/v3/series", transport.MaxListBytes, &out)
	if r.Next != transport.NextDone || httpclient.IsAttemptTimeout(r.Err) {
		t.Errorf("expired caller, transient error: next %v marked %v, want NextDone and unmarked", r.Next, httpclient.IsAttemptTimeout(r.Err))
	}
}

// TestChangedNamesAnotherRawVersion pins that To is set from the raw versions: a key
// "11" presents 4.1111.0.1 and 4.111.0.1 alike, and the answer still reads as a
// change, with the failure's status and Retry-After on the Result.
func TestChangedNamesAnotherRawVersion(t *testing.T) {
	f := newFake(t, nil)
	c, err := transport.New(f.srv.URL, masked.NewSecret("11"), transport.Config{BaseDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	d := detect(t, c, f, "4.1111.0.1")
	f.set(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Application-Version", "4.111.0.1")
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	var out any
	r := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
	sc, ok := errors.AsType[*arrapi.ServerChangedError](r.Err)
	if !ok || sc.To == "" || sc.From != sc.To || !strings.Contains(sc.Error(), "the server behind the URL changed") {
		t.Fatalf("Err = %v, want a change between two versions the key presents alike", r.Err)
	}
	if r.Status != http.StatusServiceUnavailable || r.RetryAfter != 7*time.Second {
		t.Errorf("Status %d RetryAfter %v, want 503 and 7s", r.Status, r.RetryAfter)
	}
}

// TestRedirectRefusalKeepsItsFacts pins the two terminal redirect ends: a caller's
// CheckRedirect refusal keeps the wait its error asks for, and a 3xx net/http
// discarded for a malformed Location keeps its Retry-After though it left no body.
func TestRedirectRefusalKeepsItsFacts(t *testing.T) {
	t.Run("a caller's refusal", func(t *testing.T) {
		f := newFake(t, nil)
		hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return &keyedErr{key: testKeyText, hint: 3 * time.Second}
		}}
		c := newClient(t, f.srv.URL, transport.Config{HTTPClient: hc})
		d := detect(t, c, f, v4)
		f.set(routes(map[string]http.HandlerFunc{"/api/v3/series": redirectTo(http.StatusFound, "/hop", v4)}))
		var out any
		r := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
		if r.Verdict != transport.VerdictTransport || r.Next != transport.NextDone || r.RetryAfter != 3*time.Second {
			t.Errorf("verdict %v next %v RetryAfter %v, want a terminal refusal asking 3s", r.Verdict, r.Next, r.RetryAfter)
		}
	})
	t.Run("a refusal above a second client's error", func(t *testing.T) {
		f := newFake(t, nil)
		hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return &factsOver{keyedTransient{keyedErr{key: testKeyText, timeout: true, hint: 3 * time.Second}}, innerDoError(t, errors.New("inner refused"))}
		}}
		c := newClient(t, f.srv.URL, transport.Config{HTTPClient: hc})
		d := detect(t, c, f, v4)
		f.set(routes(map[string]http.HandlerFunc{"/api/v3/series": redirectTo(http.StatusFound, "/hop", v4)}))
		var out any
		r := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
		if r.Verdict != transport.VerdictTransport || r.Next != transport.NextDone || r.RetryAfter != 3*time.Second || r.Cause != httpclient.CauseTimeout {
			t.Errorf("verdict %v next %v RetryAfter %v Cause %v, want a terminal refusal asking 3s, read as a timeout", r.Verdict, r.Next, r.RetryAfter, r.Cause)
		}
	})
	t.Run("a malformed Location", func(t *testing.T) {
		f := newFake(t, nil)
		c := newClient(t, f.srv.URL, transport.Config{})
		d := detect(t, c, f, v4)
		f.set(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Application-Version", v4)
			w.Header().Set("Retry-After", "4")
			w.Header().Set("Location", "http://[::1")
			w.WriteHeader(http.StatusFound)
		})
		var out any
		r := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
		se, ok := errors.AsType[*arrapi.StatusError](r.Err)
		if !ok || r.Status != http.StatusFound || r.RetryAfter != 4*time.Second || se.RetryAfterHint() != 4*time.Second {
			t.Errorf("Err %v Status %d RetryAfter %v, want the 302 and its 4s on the Result and the StatusError", r.Err, r.Status, r.RetryAfter)
		}
	})
}

type stalledRead struct{ ctx context.Context }

func (b stalledRead) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, errors.New("stream closed")
}
func (stalledRead) Close() error { return nil }

func TestAttemptTimeoutMarksAnAcceptedBodyRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := transport.Config{Timeout: 10 * time.Millisecond}
		cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			h := http.Header{"X-Application-Version": {v4}}
			if req.URL.Path == "/api/v3/system/status" {
				return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(`{"appName":"Sonarr","version":"` + v4 + `"}`)), Request: req}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: stalledRead{req.Context()}, Request: req}, nil
		})}
		c := newClient(t, "http://sonarr:8989", cfg)
		r := transport.NewProbeRun()
		var status struct{ AppName string }
		meta, res := c.Probe(t.Context(), r, "/api/v3/system/status", "/api/v3/system/status", &status)
		epoch, ok := r.Anchor()
		if res.Err != nil || !ok {
			t.Fatalf("detection probe: %v (anchored %v)", res.Err, ok)
		}
		d := &transport.Detection{Identity: transport.Identity{App: "Sonarr", AppVersion: meta.AppVersion}, Epoch: epoch, API: arrapi.APIv3}
		c.Install(d)
		var out any
		got := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
		if got.Next != transport.NextRetry || got.Cause != httpclient.CauseTimeout {
			t.Errorf("next %v cause %v, want NextRetry and timeout", got.Next, got.Cause)
		}
		inner := errors.Unwrap(got.Err)
		if !httpclient.IsAttemptTimeout(got.Err) || httpclient.IsAttemptTimeout(inner) || !transport.IsBodyRead(inner) {
			t.Errorf("Err = %v: want the attempt-timeout mark outermost, over the body read", got.Err)
		}
	})
}
