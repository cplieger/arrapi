package arrtest_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/arrtest"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
)

var key = masked.NewSecret("test-key")

func sonarrClient(t *testing.T, srv *arrtest.Server, hc *http.Client) *sonarr.Client {
	t.Helper()
	url, opts := "http://sonarr.test", []sonarr.Option{sonarr.WithLogger(slog.New(slog.DiscardHandler)), sonarr.WithBaseDelay(time.Millisecond)}
	if hc == nil {
		url = srv.URL()
	} else {
		opts = append(opts, sonarr.WithHTTPClient(hc))
	}
	c, err := sonarr.New(url, key, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// A recording comes from somebody's own server: it holds no address, and no hash, which a
// key and a torrent's identity both are.
func TestRecordingsHoldNoAddressAndNoHash(t *testing.T) {
	bad := regexp.MustCompile(`(?i):\\?/\\?/|\b[0-9a-f]{32}\b|\b[0-9a-f]{40}\b|\b(10\.\d+|127\.\d+|192\.168|172\.(1[6-9]|2\d|3[01]))\.\d+\.\d+`)
	files := os.DirFS("recorded")
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, name)
		if at := bad.FindIndex(b); at != nil {
			t.Errorf("%s holds an address or a hash at byte %d", name, at[0])
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Every recorded server answers its client's reads, over a socket and in process.
func TestRecordedServers(t *testing.T) {
	for _, app := range []arrtest.App{arrtest.Sonarr4, arrtest.Sonarr5} {
		for _, inProcess := range []bool{false, true} {
			t.Run(string(app), func(t *testing.T) {
				srv := arrtest.New(t, app)
				var hc *http.Client
				if inProcess {
					hc = srv.Client()
				}
				c := sonarrClient(t, srv, hc)
				list, err := c.Series(t.Context())
				if err != nil || len(list) != 1 {
					t.Fatalf("Series = %d series, %v; want one", len(list), err)
				}
				eps, err := c.EpisodesWithFiles(t.Context(), list[0].ID)
				if err != nil || len(eps) == 0 {
					t.Errorf("EpisodesWithFiles = %d episodes, %v", len(eps), err)
				}
				if h, err := c.HistorySince(t.Context(), time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil || len(h) == 0 {
					t.Errorf("HistorySince = %d records, %v", len(h), err)
				}
			})
		}
	}
	t.Run(string(arrtest.Radarr), func(t *testing.T) {
		c, err := radarr.New(arrtest.New(t, arrtest.Radarr).URL(), key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		if movies, err := c.Movies(t.Context()); err != nil || len(movies) != 2 {
			t.Errorf("Movies = %d movies, %v; want two", len(movies), err)
		}
	})
}

func recording(answers string) fstest.MapFS {
	return fstest.MapFS{
		"answers.json":       {Data: []byte(answers)},
		"system-status.json": {Data: []byte(`{"appName":"Sonarr","version":"4.0.20.3014"}`)},
		"tag.json":           {Data: []byte(`[{"id":1,"label":"one"}]`)},
		"cover.jpg":          {Data: []byte("\xff\xd8")},
	}
}

func get(t *testing.T, srv *arrtest.Server, target string) (code int, version, contentType, body string) {
	t.Helper()
	resp, err := srv.Client().Get("http://any.test" + target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("X-Application-Version"), resp.Header.Get("Content-Type"), string(b)
}

func TestLoadServesARecording(t *testing.T) {
	srv := arrtest.Load(t, recording(`[
		{"path":"/api/v3/tag","file":"tag.json"},
		{"path":"/cover","file":"cover.jpg","contentType":"image/jpeg"},
		{"path":"/gone","status":404,"noVersion":true},
		{"path":"/first","status":200},
		{"path":"/last","status":599},
		{"path":"/history","query":"date=*&kind=1","file":"tag.json"}
	]`))
	const json, v = "application/json; charset=utf-8", "4.0.20.3014"
	for target, want := range map[string]struct {
		version, contentType, body string
		code                       int
	}{
		"/api/v3/tag":                 {v, json, `[{"id":1,"label":"one"}]`, 200},
		"/api/v3/tag?x=1":             {v, "", "", 404},
		"/cover":                      {v, "image/jpeg", "\xff\xd8", 200},
		"/gone":                       {"", "", "", 404},
		"/history?date=2026&kind=1":   {v, json, `[{"id":1,"label":"one"}]`, 200},
		"/history?date=2026&kind=2":   {v, "", "", 404},
		"/history?date=2026":          {v, "", "", 404},
		"/history?until=2026&kind=1":  {v, "", "", 404},
		"/first":                      {v, "", "", 200},
		"/last":                       {v, "", "", 599},
		"/nothing/recorded/for/this/": {v, "", "", 404},
	} {
		code, version, contentType, body := get(t, srv, target)
		if code != want.code || version != want.version || contentType != want.contentType || body != want.body {
			t.Errorf("GET %s = %d %q %q %q, want %+v", target, code, version, contentType, body, want)
		}
	}
}

// refusals runs f with a testing.TB that notes a failure in place of failing t.
func refusals(t *testing.T, f func(testing.TB)) (refused bool) {
	t.Helper()
	tb := &noted{TB: t}
	defer func() {
		_ = recover() // noted's Fatalf
		refused = tb.failed
	}()
	f(tb)
	return false
}

type noted struct {
	testing.TB
	failed bool
}

func (n *noted) Errorf(string, ...any) { n.failed = true }

func (n *noted) Fatalf(string, ...any) {
	n.failed = true
	panic(http.ErrAbortHandler)
}

func TestLoadRefuses(t *testing.T) {
	good := `[{"path":"/api/v3/tag","file":"tag.json"}]`
	for name, edit := range map[string]func(fstest.MapFS){
		"a file that is not there": func(m fstest.MapFS) { delete(m, "tag.json") },
		"no answers":               func(m fstest.MapFS) { delete(m, "answers.json") },
		"a misspelled field":       func(m fstest.MapFS) { m["answers.json"].Data = []byte(`[{"path":"/x","fiel":"tag.json"}]`) },
		"no version":               func(m fstest.MapFS) { m["system-status.json"].Data = []byte(`{}`) },
		"a path with a query":      func(m fstest.MapFS) { m["answers.json"].Data = []byte(`[{"path":"/x?a=1","file":"tag.json"}]`) },
		"a status that is none":    func(m fstest.MapFS) { m["answers.json"].Data = []byte(`[{"path":"/x","status":-1}]`) },
		"a passkey":                func(m fstest.MapFS) { m["tag.json"].Data = []byte(`[{"url":"https://x.test/?PassKey=1"}]`) },
	} {
		t.Run(name, func(t *testing.T) {
			m := recording(good)
			edit(m)
			if !refusals(t, func(tb testing.TB) { arrtest.Load(tb, m) }) {
				t.Error("Load took it")
			}
		})
	}
}

func TestHandle(t *testing.T) {
	srv := arrtest.Load(t, recording(`[{"path":"/api/v3/tag","file":"tag.json"}]`))
	srv.Handle("/api/", func(w http.ResponseWriter, _ *http.Request) { srv.Write(w, http.StatusCreated, []byte(`"below"`)) })
	srv.Handle("/api/v3/", func(w http.ResponseWriter, _ *http.Request) { srv.Write(w, http.StatusAccepted, nil) })
	first := true
	srv.Handle("/cover", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		srv.Write(w, http.StatusOK, []byte("png"))
	})
	if _, _, ct, _ := get(t, srv, "/cover"); ct != "image/png" {
		t.Errorf("Write sent Content-Type %q in place of the one set", ct)
	}
	srv.Handle("/api/v3/tag", func(w http.ResponseWriter, r *http.Request) {
		if first {
			first = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		srv.Answer(w, r)
	})
	for i, want := range []struct {
		target string
		code   int
	}{{"/api/v3/tag", 502}, {"/api/v3/tag", 200}, {"/api/v3/series", 202}, {"/api/v5/series", 201}, {"/api", 404}} {
		if code, _, _, _ := get(t, srv, want.target); code != want.code {
			t.Errorf("request %d, %s = %d, want %d", i, want.target, code, want.code)
		}
	}
}

func TestAnUpgradeAndAnotherKey(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr4)
	c := sonarrClient(t, srv, nil)
	p, err := c.Pin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	srv.SetVersion("4.0.21.1")
	if _, err := p.Series(t.Context()); arrapi.KindOf(err) != arrapi.KindChanged {
		t.Errorf("a pinned read after the upgrade = %v, want KindChanged", err)
	}
	if srv.Version() != "4.0.21.1" {
		t.Errorf("Version = %q", srv.Version())
	}
	srv.RequireKey("another-key")
	if _, err := c.Tags(t.Context()); arrapi.KindOf(err) != arrapi.KindUnauthorized {
		t.Errorf("a read with the old key = %v, want KindUnauthorized", err)
	}
	if r := srv.Requests(); len(r) == 0 || r[0] != (arrtest.Request{Method: "GET", Target: "/api", Key: "test-key"}) {
		t.Errorf("Requests = %+v, want GET /api with the key first", r)
	}
}

func TestDropAfter(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr5)
	c := sonarrClient(t, srv, srv.DropAfter("/api/v5/system/status"))
	if err := c.RescanSeries(t.Context(), 1); !errors.Is(err, arrapi.ErrCommandNotSent) {
		t.Errorf("RescanSeries = %v, want ErrCommandNotSent", err)
	}
	if slices.ContainsFunc(srv.Requests(), func(r arrtest.Request) bool { return r.Method == http.MethodPost }) {
		t.Errorf("Requests = %+v, want no command", srv.Requests())
	}
}

func TestDropAfterCountsFromItsCall(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr5)
	get(t, srv, "/api")
	hc := srv.DropAfter("/api")
	for i, dropped := range []bool{false, true} {
		resp, err := hc.Get("https://any.test/api")
		if err == nil {
			resp.Body.Close()
		}
		if (err != nil) != dropped {
			t.Errorf("request %d after the call = %v, want it dropped: %v", i+1, err, dropped)
		}
	}
}

func TestHandleRefusesWhatIsNoPath(t *testing.T) {
	srv := arrtest.New(t, arrtest.Radarr)
	for _, path := range []string{"GET /api/v3/movie", "api/v3/movie", "/api/v3/movie?x=1", ""} {
		if !refusals(t, func(tb testing.TB) { arrtest.New(tb, arrtest.Radarr).Handle(path, srv.Answer) }) {
			t.Errorf("Handle took %q", path)
		}
	}
	if !refusals(t, func(tb testing.TB) { arrtest.New(tb, "sonarr") }) {
		t.Error("New took an app that is none")
	}
}

// A command's body is on record, and a command that never gets an answer ends with its
// caller, in a bubble too.
func TestACommandThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.New(t, arrtest.Sonarr5)
		srv.Handle("/api/v5/command", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := sonarrClient(t, srv, srv.Client()).RescanSeries(ctx, 7); !errors.Is(err, arrapi.ErrCommandOutcomeUnknown) {
			t.Errorf("RescanSeries = %v, want ErrCommandOutcomeUnknown", err)
		}
		all := srv.Requests()
		if last := all[len(all)-1]; last.Method != http.MethodPost || !strings.Contains(last.Body, `"seriesId":7`) {
			t.Errorf("the last request = %+v, want the command with its series", last)
		}
	})
}

// A Sonarr 5 behind a proxy that hides /api and /api/v5 is recognised by its /api/v3.
func TestSonarr5BehindAProxyThatHidesItsAPI(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr5)
	hide := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }
	srv.Handle("/api", hide)
	srv.Handle("/api/v5/", hide)
	_, err := sonarrClient(t, srv, nil).Info(t.Context())
	if ue, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); !ok || ue.Reason != arrapi.ReasonV5Unreachable {
		t.Errorf("Info = %v, want ReasonV5Unreachable", err)
	}
}

// An answer that never comes, and one cut off in the middle, inside a synctest bubble.
func TestAnswersThatFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.New(t, arrtest.Sonarr5)
		srv.Handle("/api/v5/series", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		srv.Handle("/api/v5/tag", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			srv.Write(w, http.StatusOK, []byte(`[{"id":1`))
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		})
		c := sonarrClient(t, srv, srv.Client())
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if _, err := c.Series(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Series = %v, want the deadline", err)
		}
		if _, err := c.Tags(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("Tags = %v, want io.ErrUnexpectedEOF", err)
		}
	})
}

// The app under test may stop only after the stand-in is gone: a request that a function
// still holds then ends with its connection.
func TestTheEndOfTheTestEndsAHeldRequest(t *testing.T) {
	for name, client := range map[string]func(*arrtest.Server) (*http.Client, string){
		"a socket":   func(s *arrtest.Server) (*http.Client, string) { return http.DefaultClient, s.URL() },
		"in process": func(s *arrtest.Server) (*http.Client, string) { return s.Client(), "http://any.test" },
	} {
		ended := make(chan struct{})
		t.Run(name, func(t *testing.T) {
			srv := arrtest.New(t, arrtest.Radarr)
			held := make(chan struct{})
			srv.Handle("/held", func(_ http.ResponseWriter, r *http.Request) { close(held); <-r.Context().Done() })
			hc, url := client(srv)
			go func() {
				defer close(ended)
				if resp, err := hc.Get(url + "/held"); err == nil {
					resp.Body.Close()
				}
			}()
			<-held
		})
		<-ended
	}
}
