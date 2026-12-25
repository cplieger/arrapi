// Package arrtest is a server for the tests of the clients: it answers on 127.0.0.1
// with the recorded answers of testdata, or what a test wants. It imports testing, so
// only tests may import it.
package arrtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Answer is what the server says to one request.
type Answer struct {
	Body     string
	Location string
	Status   int  // 200 when 0
	Break    bool // the connection breaks off instead
}

// Server answers each request by its method, path and query.
type Server struct {
	t      *testing.T
	routes map[string][]Answer
	any    *Answer
	// URL is its address.
	URL    string
	sent   []string
	bodies []string
	keys   []string
	mu     sync.Mutex
}

// New is a server that knows nothing yet: a request nobody told it of fails the test.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{t: t, routes: map[string][]Answer{}}
	h := httptest.NewServer(s)
	t.Cleanup(h.Close)
	s.URL = h.URL
	return s
}

// On sets the answers to request, such as "GET /api/v5/tag", in their order; the last
// one stays. The order of a query's names does not matter.
func (s *Server) On(request string, answers ...Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[canonical(request)] = answers
}

// Any is what every request gets that On does not know.
func (s *Server) Any(a Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.any = &a
}

// Sent gives every request since the last call.
func (s *Server) Sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.sent
	s.sent = nil
	return out
}

// Bodies gives the bodies of every request so far that had one.
func (s *Server) Bodies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.bodies)
}

// Keys gives the X-Api-Key of every request so far.
func (s *Server) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.keys)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	request := canonical(r.Method + " " + r.URL.RequestURI())
	s.mu.Lock()
	s.sent = append(s.sent, request)
	s.keys = append(s.keys, r.Header.Get("X-Api-Key"))
	if len(body) > 0 {
		s.bodies = append(s.bodies, string(body))
	}
	answers := s.routes[request]
	if len(answers) == 0 && s.any != nil {
		answers = []Answer{*s.any}
	}
	if len(answers) > 1 {
		s.routes[request] = answers[1:]
	}
	s.mu.Unlock()
	if len(answers) == 0 {
		s.t.Errorf("nobody expected %s", request)
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	a := answers[0]
	if a.Break {
		panic(http.ErrAbortHandler)
	}
	if a.Location != "" {
		w.Header().Set("Location", a.Location)
	}
	if a.Status != 0 {
		w.WriteHeader(a.Status)
	}
	_, _ = io.WriteString(w, a.Body)
}

func canonical(request string) string {
	path, query, _ := strings.Cut(request, "?")
	q, err := url.ParseQuery(query)
	if err != nil || len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// OK is body with status 200.
func OK(body string) Answer { return Answer{Body: body} }

// Status is an answer with status and nothing in it.
func Status(status int) Answer { return Answer{Status: status} }

func testdata(name string) string {
	_, here, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(here), "..", "..", "testdata", filepath.FromSlash(name))
}

// File is a recorded or built answer: name is its path below testdata.
func File(t *testing.T, name string) Answer {
	t.Helper()
	b, err := os.ReadFile(testdata(name))
	if err != nil {
		t.Fatal(err)
	}
	return OK(string(b))
}

// NotFound is the 404 recorded as name: its .headers, and its .json if it had a body.
func NotFound(t *testing.T, name string) Answer {
	t.Helper()
	path := testdata(name)
	if _, err := os.Stat(path + ".headers"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path + ".json")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return Answer{Status: http.StatusNotFound, Body: string(b)}
}
