// Package arrtest is a stand-in for Sonarr or Radarr, for tests of code that reads one
// through arrapi, which runs the tests of its recorded answers on it.
//
// New serves the answers arrapi has recorded from the real servers, and Load serves
// recordings of your own. Handle puts a function in front of any path. The test reaches
// the stand-in over a socket (URL) or in process (Client), which also works in a
// testing/synctest bubble.
package arrtest

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
)

//go:embed recorded
var recorded embed.FS

// App names one of arrapi's recordings.
type App string

// The recorded servers. Sonarr has one series with its episodes and files, Radarr two
// movies. The history is a sample whose records name other series and movies.
const (
	Sonarr4 App = "sonarr/v4-api-v3"
	Sonarr5 App = "sonarr/v5-api-v5"
	Radarr  App = "radarr/api-v3"
)

// answer is one entry of answers.json. A query value * stands for any value.
type answer struct {
	Path        string `json:"path"`
	Query       string `json:"query"`
	File        string `json:"file"`        // the body; "" for none
	ContentType string `json:"contentType"` // "" is JSON
	Status      int    `json:"status"`      // 0 is 200
	NoVersion   bool   `json:"noVersion"`   // sent without X-Application-Version
}

// Request is one request the stand-in got.
type Request struct {
	Method string
	Target string // the path and query as sent
	Key    string // the X-Api-Key header
	Body   string // what a command sent
}

// Server is the stand-in, safe for concurrent use.
type Server struct {
	tb       testing.TB
	fsys     fs.FS
	mem      *httptest.Server
	sock     *httptest.Server
	key      *string
	handlers map[string]http.HandlerFunc
	version  string
	answers  []answer
	requests []Request
	mu       sync.Mutex
}

// New serves arrapi's recording of app. In a testing/synctest bubble, call it inside
// the bubble.
func New(tb testing.TB, app App) *Server {
	tb.Helper()
	fsys, err := fs.Sub(recorded, "recorded/"+string(app))
	if err == nil {
		_, err = fs.Stat(fsys, answersFile)
	}
	if err != nil {
		tb.Fatalf("arrtest: no recording of %q", app)
	}
	return Load(tb, fsys)
}

const answersFile = "answers.json"

// Load serves the recording in fsys: answers.json lists the answers, and
// system-status.json, which every folder needs, names the version they carry. It fails
// the test when a file holds the name a key or passkey goes by.
func Load(tb testing.TB, fsys fs.FS) *Server {
	tb.Helper()
	s := &Server{tb: tb, fsys: fsys, handlers: map[string]http.HandlerFunc{}}
	dec := json.NewDecoder(bytes.NewReader(s.Body(answersFile)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s.answers); err != nil {
		tb.Fatalf("arrtest: answers.json: %v", err)
	}
	var status struct{ Version string }
	if err := json.Unmarshal(s.Body("system-status.json"), &status); err != nil || status.Version == "" {
		tb.Fatalf("arrtest: system-status.json names no version: %v", err)
	}
	s.refuseSecrets()
	for _, a := range s.answers {
		s.checkPath(a.Path)
		if a.Status != 0 && (a.Status < 200 || a.Status > 599) {
			tb.Fatalf("arrtest: answers.json: status %d of %s is none a server sends", a.Status, a.Path)
		}
		if a.File != "" {
			s.Body(a.File)
		}
	}
	s.version = status.Version
	s.mem = httptest.NewTestServer(tb, http.HandlerFunc(s.serve))
	return s
}

// Body is the recorded file name as it lies in the recording. Call it from the test's own
// goroutine.
func (s *Server) Body(name string) []byte {
	s.tb.Helper()
	b, err := fs.ReadFile(s.fsys, name)
	if err != nil {
		s.tb.Fatalf("arrtest: %v", err)
	}
	return b
}

// secretNames are what a key or passkey is called in an answer or a URL.
var secretNames = []string{"x-api-key", "apikey", "api_key", "passkey", "authkey", "torrent_pass", "token="}

func (s *Server) refuseSecrets() {
	s.tb.Helper()
	err := fs.WalkDir(s.fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body := strings.ToLower(string(s.Body(name)))
		for _, n := range secretNames {
			if strings.Contains(body, n) {
				s.tb.Errorf("arrtest: %s holds %q: take the key out of the recording", name, n)
			}
		}
		return nil
	})
	if err != nil {
		s.tb.Fatalf("arrtest: %v", err)
	}
}

// URL is the base URL of a loopback socket, opened by the first call.
func (s *Server) URL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sock == nil {
		s.sock = httptest.NewTestServer(s.tb, http.HandlerFunc(s.serve))
		s.sock.Start()
	}
	return s.sock.URL
}

// Client reaches the stand-in in process, whatever host the base URL names.
func (s *Server) Client() *http.Client { return s.mem.Client() }

// DropAfter is Client until the next request for path arrived. From then on every new
// connection is refused, and each request needs a new one, so a command sent after that
// request never leaves.
func (s *Server) DropAfter(path string) *http.Client {
	base, ok := s.mem.Client().Transport.(*http.Transport)
	if !ok {
		s.tb.Fatalf("arrtest: httptest's client has no *http.Transport")
	}
	tr := base.Clone()
	tr.DisableKeepAlives = true
	before := len(s.Requests())
	gate := func(dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			if slices.ContainsFunc(s.Requests()[before:], func(r Request) bool { return r.path() == path }) {
				return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
			}
			return dial(ctx, network, addr)
		}
	}
	tr.DialContext, tr.DialTLSContext = gate(tr.DialContext), gate(tr.DialTLSContext)
	return &http.Client{Transport: tr}
}

func (r Request) path() string {
	path, _, _ := strings.Cut(r.Target, "?")
	return path
}

// Handle answers path with h from now on, in place of a recorded answer. A path that
// ends in "/" stands for everything below it, and the longest such path wins. h gets
// every method and every query of the path.
func (s *Server) Handle(path string, h http.HandlerFunc) {
	s.tb.Helper()
	s.checkPath(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[path] = h
}

// checkPath fails the test on a path no request can have.
func (s *Server) checkPath(path string) {
	s.tb.Helper()
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?# ") {
		s.tb.Fatalf("arrtest: %q is no path: write it without a method or a query, such as /api/v5/series", path)
	}
}

// Version is the version the answers carry.
func (s *Server) Version() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// SetVersion makes every later answer carry version, as after an upgrade. The bodies
// stay as recorded, so the version Info shows stays too.
func (s *Server) SetVersion(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = version
}

// RequireKey answers 401 to every later request with another key. Until then any key is
// good.
func (s *Server) RequireKey(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = &key
}

// Requests are the requests so far, in the order they came.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("X-Api-Key")
	// Read here, because net/http tells a handler that its client is gone only once the
	// request's body has been read.
	body, _ := io.ReadAll(r.Body)
	// The end of the test ends the request too, since closing the server waits for every
	// function that still holds one.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(s.tb.Context(), cancel)()
	r = r.WithContext(ctx)
	r.Body = io.NopCloser(bytes.NewReader(body))
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Target: r.URL.RequestURI(), Key: key, Body: string(body)})
	refused := s.key != nil && *s.key != key
	h := s.handler(r.URL.Path)
	s.mu.Unlock()
	switch {
	case refused:
		w.WriteHeader(http.StatusUnauthorized)
	case h != nil:
		h(w, r)
	default:
		s.Answer(w, r)
	}
}

// handler is path's handler; s.mu is held.
func (s *Server) handler(path string) http.HandlerFunc {
	if h := s.handlers[path]; h != nil {
		return h
	}
	var best string
	for p := range s.handlers {
		if strings.HasSuffix(p, "/") && strings.HasPrefix(path, p) && len(p) > len(best) {
			best = p
		}
	}
	return s.handlers[best]
}

// Answer writes the recorded answer to r. Without one it notes the request in the test's
// log and writes a 404 with the version, as Sonarr and Radarr do for a path they do not
// serve and an item they do not have. A function given to Handle calls it for the
// requests it leaves alone.
func (s *Server) Answer(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(s.answers, func(a answer) bool {
		return r.Method == http.MethodGet && a.Path == r.URL.Path && queryMatches(a.Query, r.URL.RawQuery)
	})
	if i < 0 {
		s.tb.Logf("arrtest: no answer for %s %s, so it is a 404", r.Method, r.URL.RequestURI())
		s.Write(w, http.StatusNotFound, nil)
		return
	}
	a := s.answers[i]
	var body []byte
	if a.File != "" {
		body, _ = fs.ReadFile(s.fsys, a.File) // Load has read it
	}
	version := s.Version()
	if a.NoVersion {
		version = ""
	}
	write(w, cmp.Or(a.Status, http.StatusOK), version, a.ContentType, body)
}

// Write answers with status and body and the version. A body is JSON unless you set
// another Content-Type.
func (s *Server) Write(w http.ResponseWriter, status int, body []byte) {
	write(w, status, s.Version(), "", body)
}

func write(w http.ResponseWriter, status int, version, contentType string, body []byte) {
	if version != "" {
		w.Header().Set("X-Application-Version", version)
	}
	if len(body) > 0 && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", cmp.Or(contentType, "application/json; charset=utf-8"))
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func queryMatches(recorded, got string) bool {
	return slices.EqualFunc(strings.Split(recorded, "&"), strings.Split(got, "&"), func(rec, sent string) bool {
		name, wild := strings.CutSuffix(rec, "=*")
		return rec == sent || wild && strings.HasPrefix(sent, name+"=")
	})
}
