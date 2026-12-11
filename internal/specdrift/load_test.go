package specdrift

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// rawGitHub answers raw.githubusercontent.com requests in place of the network: each
// URL's next code, repeating the last, with testDoc on a 200.
type rawGitHub struct {
	codes map[string][]int
	hits  map[string]int
	mu    sync.Mutex
}

func (g *rawGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	u := r.URL.String()
	codes, ok := g.codes[u]
	if !ok {
		return nil, fmt.Errorf("unrouted %s", u)
	}
	code := codes[min(g.hits[u], len(codes)-1)]
	g.hits[u]++
	body := ""
	if code == http.StatusOK {
		body = testDoc
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (g *rawGitHub) requests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, h := range g.hits {
		n += h
	}
	return n
}

// serve routes c's upstream and mirror URLs through http.DefaultTransport, which
// Load's client uses, for the test's lifetime, with c out of Load's cache on both
// ends so a rerun in the same binary downloads again.
func serve(t *testing.T, c *Contract, upstream, mirror []int) *rawGitHub {
	t.Helper()
	g := &rawGitHub{codes: map[string][]int{c.URL(): upstream, c.MirrorURL(): mirror}, hits: map[string]int{}}
	saved := http.DefaultTransport
	http.DefaultTransport = g
	forget(c)
	t.Cleanup(func() {
		http.DefaultTransport = saved
		forget(c)
	})
	return g
}

func forget(c *Contract) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.docs, *c)
	delete(cache.errs, *c)
}

// recordTB records Load's logs and fatal failures, ending the goroutine on Fatal as
// testing.T does.
type recordTB struct {
	testing.TB
	logs, fatals []string
}

func (r *recordTB) Log(args ...any) { r.logs = append(r.logs, fmt.Sprint(args...)) }

func (r *recordTB) Fatal(args ...any) {
	r.fatals = append(r.fatals, fmt.Sprint(args...))
	runtime.Goexit()
}

func load(t *testing.T, c *Contract) (*Doc, *recordTB) {
	t.Helper()
	tb := &recordTB{TB: t}
	var d *Doc
	done := make(chan struct{})
	go func() {
		defer close(done)
		d = Load(tb, c)
	}()
	<-done
	return d, tb
}

func contract(name string) *Contract {
	return &Contract{Name: name, Repo: "Owner/" + name, Branch: "main", Path: "openapi.json", Mirror: name + ".json"}
}

func TestLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("Load skips under -short")
	}
	t.Run("upstream answers once per binary, silently", func(t *testing.T) {
		c := contract("load-upstream")
		g := serve(t, c, []int{200}, []int{500})
		d, tb := load(t, c)
		if d == nil || len(tb.logs) != 0 || len(tb.fatals) != 0 {
			t.Fatalf("Load = %v, logs %q, fatals %q; want the document and nothing logged", d, tb.logs, tb.fatals)
		}
		if again, _ := load(t, c); again != d || g.requests() != 1 {
			t.Errorf("a second Load = %p after %d requests, want the cached %p after 1", again, g.requests(), d)
		}
	})
	t.Run("the mirror after upstream's backoff, with a warning", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := contract("load-mirror")
			serve(t, c, []int{500}, []int{200})
			start := time.Now()
			d, tb := load(t, c)
			if d == nil || len(tb.fatals) != 0 || len(tb.logs) != 1 || !strings.Contains(tb.logs[0], "WARNING: load-mirror document") {
				t.Fatalf("Load = %v, logs %q, fatals %q; want the mirror's document and one warning", d, tb.logs, tb.fatals)
			}
			if took := time.Since(start); took != 6*time.Second {
				t.Errorf("Load took %v, want the 2s and 4s waits between upstream's attempts", took)
			}
		})
	})
	t.Run("both failing fails every Load with one error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := contract("load-failing")
			g := serve(t, c, []int{500}, []int{404})
			d, tb := load(t, c)
			if d != nil || len(tb.fatals) != 1 || !strings.Contains(tb.fatals[0], "load-failing document unavailable") {
				t.Fatalf("Load = %v, fatals %q; want one failure", d, tb.fatals)
			}
			sent := g.requests()
			if _, again := load(t, c); len(again.fatals) != 1 || again.fatals[0] != tb.fatals[0] || g.requests() != sent {
				t.Errorf("a second Load failed with %q after %d more requests, want the same error and none", again.fatals, g.requests()-sent)
			}
		})
	})
}

// A download on a cancelled context sends its first attempt at once and no retry.
func TestDownloadCancelledSendsOnlyTheFirstAttempt(t *testing.T) {
	c := contract("download-cancelled")
	g := serve(t, c, []int{500}, []int{500})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	const downloads = 64
	for range downloads {
		if d, err := download(ctx, c.URL(), time.Second); d != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("download = (%v, %v), want context.Canceled", d, err)
		}
	}
	if n := g.requests(); n != downloads {
		t.Errorf("%d cancelled downloads sent %d requests, want one each", downloads, n)
	}
}
