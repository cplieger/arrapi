package transport

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/cplieger/go/masked"
)

const (
	iv4 = "4.0.20.3014"
	iv5 = "5.0.0.1"
)

func versioned(v, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Application-Version", v)
		_, _ = w.Write([]byte(body))
	}
}

// storeFromOutside advances the State as another call's answer naming v would.
func storeFromOutside(c *Client, v string) {
	s := c.state.Load()
	c.state.Store(&State{Epoch: s.Epoch + 1, AppVersion: v, Path: "/api/v3/tag"})
}

func TestAnchorIsTheComparedState(t *testing.T) {
	var statusSeen atomic.Int64
	var nothingAnswers atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if nothingAnswers.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == "/api/v3/system/status" {
			statusSeen.Add(1)
		}
		versioned(iv4, `{}`)(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	var out any
	c.Probe(t.Context(), NewProbeRun(), "/api", "/api", &out)
	if s := c.State(); s.Epoch != 1 || s.AppVersion != iv4 {
		t.Fatalf("State = %+v, want epoch 1 at %s", s, iv4)
	}

	r := NewProbeRun()
	var once atomic.Bool
	c.afterCompare = func() {
		if once.CompareAndSwap(false, true) {
			storeFromOutside(c, iv5)
		}
	}
	c.Probe(t.Context(), r, "/api", "/api", &out)
	c.afterCompare = nil
	if epoch, ok := r.Anchor(); !ok || epoch != 1 {
		t.Errorf("Anchor() = (%d, %v), want the compared epoch 1", epoch, ok)
	}
	_, res := c.Probe(t.Context(), r, "/api/v3/system/status", "/api/v3/system/status", &out)
	if res.Verdict != VerdictRefused || statusSeen.Load() != 0 {
		t.Errorf("status probe verdict %v, server saw %d status requests; want refused and none", res.Verdict, statusSeen.Load())
	}

	unidentified := NewProbeRun()
	nothingAnswers.Store(true)
	c.Probe(t.Context(), unidentified, "/api", "/api", &out)
	if _, ok := unidentified.Anchor(); ok {
		t.Error("a run whose answers named no server reports an anchor")
	}
	if unidentified.Answered() != "/api" {
		t.Errorf("Answered() = %q, want /api", unidentified.Answered())
	}
}

func TestObserveLostCASIsJudgedAgain(t *testing.T) {
	srv := httptest.NewServer(versioned(iv5, `[]`))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	c.state.Store(&State{Epoch: 1, AppVersion: iv4})
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: 1}
	var once atomic.Bool
	c.afterCompare = func() {
		if once.CompareAndSwap(false, true) {
			storeFromOutside(c, iv5)
		}
	}
	var out any
	c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
	if s := c.State(); s.Epoch != 2 || s.AppVersion != iv5 || s.Path != "/api/v3/tag" {
		t.Errorf("State = %+v, want the outside store kept: the answer agrees with it once judged again", s)
	}
}

// A lost CAS against a third version is judged again and stores the answer's own.
func TestObserveLostCASToAnotherVersionStoresTheAnswer(t *testing.T) {
	srv := httptest.NewServer(versioned(iv5, `[]`))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	c.state.Store(&State{Epoch: 1, AppVersion: iv4})
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: 1}
	var once atomic.Bool
	c.afterCompare = func() {
		if once.CompareAndSwap(false, true) {
			storeFromOutside(c, "6.0.0.1")
		}
	}
	var out any
	c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
	if s := c.State(); s.Epoch != 3 || s.AppVersion != iv5 || s.Path != "/api/v3/series" {
		t.Errorf("State = %+v, want epoch 3 at %s from /api/v3/series", s, iv5)
	}
}

type closeTracker struct {
	io.Reader
	closed atomic.Bool
}

func (b *closeTracker) Close() error { b.closed.Store(true); return nil }

func TestMarkUnknownLosingItsCASToANewerStateKeepsIt(t *testing.T) {
	c, err := New("http://arr.test", masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	at := c.State().Epoch
	var once atomic.Bool
	c.afterCompare = func() {
		if once.CompareAndSwap(false, true) {
			storeFromOutside(c, iv5)
		}
	}
	_, ok := c.MarkUnknown("/api/v3/system/status", at)
	c.afterCompare = nil
	if s := c.State(); ok || s.Epoch != at+1 || s.AppVersion != iv5 {
		t.Errorf("mark = %v, State %+v; want no mark over the newer State at epoch %d naming %s", ok, s, at+1, iv5)
	}
}

func TestRefusedRequestBodyIsClosed(t *testing.T) {
	c, err := New("http://sonarr:8989", masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	c.state.Store(&State{Epoch: 2, AppVersion: iv5})
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: 1}
	body := &closeTracker{Reader: strings.NewReader(`{}`)}
	req, err := http.NewRequestWithContext(withTag(t.Context(), newTag("/api/v3/command", d, nil)), http.MethodPost, "http://sonarr:8989/api/v3/command", body)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := c.cmd.Transport.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if _, ok := err.(*notSentError); !ok || !body.closed.Load() {
		t.Errorf("RoundTrip = %v, body closed %v; want *notSentError with the body closed", err, body.closed.Load())
	}
}

func TestUntaggedRequestIsNeverSent(t *testing.T) {
	var seen atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { seen.Add(1) }))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	body := &closeTracker{Reader: strings.NewReader(`{}`)}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/api/v3/command", body)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := c.data.Transport.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || seen.Load() != 0 || !body.closed.Load() {
		t.Errorf("RoundTrip = %v, server saw %d, body closed %v; want an error, nothing sent and the body closed", err, seen.Load(), body.closed.Load())
	}
}

// refusedClient dials through net/http's own transport, which reports the httptrace
// events the witness reads, and fails every dial as a refused connection does.
func refusedClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		},
	}}
}

// witness sends one command through c as send does, on a detection at the client's
// own epoch, and returns the tag that watched it.
func witness(ctx context.Context, t *testing.T, c *Client) *tag {
	t.Helper()
	tg := newTag("/api/v3/command", &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: c.state.Load().Epoch}, nil)
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(withTag(ctx, tg), tg.trace()), http.MethodPost, c.base+"/api/v3/command", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, _ := c.cmd.Do(req)
	if resp != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	return tg
}

// TestUnsentWitnessesTheConnection pins the witness the certainly-not-sent verdict
// rests on, independently of the error shape a command ends up carrying.
func TestUnsentWitnessesTheConnection(t *testing.T) {
	srv := httptest.NewServer(versioned(iv4, `{"id":7}`))
	t.Cleanup(srv.Close)

	t.Run("nothing was handed to the next RoundTripper", func(t *testing.T) {
		c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(c.Close)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		tg := witness(ctx, t, c)
		if !tg.unsent() || tg.left {
			t.Errorf("unsent() = %v with left %v, want true on a context canceled before dispatch", tg.unsent(), tg.left)
		}
	})

	t.Run("a connection was asked for and never got", func(t *testing.T) {
		c, err := New("http://sonarr.test:8989", masked.NewSecret("test-key"), Config{HTTPClient: refusedClient()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(c.Close)
		tg := witness(t.Context(), t, c)
		if !tg.unsent() || !tg.gotten.Load() || tg.delivered.Load() {
			t.Errorf("unsent() = %v (gotten %v, delivered %v), want true on a refused dial", tg.unsent(), tg.gotten.Load(), tg.delivered.Load())
		}
	})

	t.Run("an answered attempt", func(t *testing.T) {
		c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(c.Close)
		tg := witness(t.Context(), t, c)
		if tg.unsent() || !tg.delivered.Load() {
			t.Errorf("unsent() = %v (delivered %v), want false once a connection answered", tg.unsent(), tg.delivered.Load())
		}
	})
}

// A self-marked attempt whose header-less answer arrives after another header-less
// store holds a mark that is no longer the State's, so its answer advances the epoch.
func TestHeaderlessAnswerPastItsSelfMarkAdvances(t *testing.T) {
	c, err := New("http://sonarr:8989", masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	c.state.Store(&State{Epoch: 3, Path: "/api/v3/tag"})
	d := (&Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: 1}).UnderSelfMark(2)
	tg := newTag("/api/v3/series", d, nil)
	c.markHeaderless(tg)
	if s := c.State(); s.Epoch != 4 || s.AppVersion != "" || s.Path != "/api/v3/series" {
		t.Errorf("State = %+v, want epoch 4 with no version from /api/v3/series", s)
	}
	if tg.holdsSelfMark() {
		t.Errorf("the attempt still holds self mark %d after a store past it", tg.selfMark)
	}
}
