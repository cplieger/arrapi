// Package arr is what the clients of Sonarr and Radarr share: finding out which
// server answers, the calls that are alike, and the rows both write alike.
package arr

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

// maxAnswer is the longest answer. Both servers send the whole library at once,
// about 6 KB for a film and 15 KB for a series of Sonarr 5.
const maxAnswer = 128 << 20

// The names the servers give themselves.
const (
	Sonarr = "Sonarr"
	Radarr = "Radarr"
)

// Server is one Sonarr or Radarr.
type Server struct {
	rest *rest.Service
	kept atomic.Pointer[known] // nil until a server answered, and after every failed call
	app  string
	apis []arrapi.API
}

// known is what a server said of itself, and when.
type known struct {
	at time.Time
	arrapi.Info
}

// keepFor is how long that counts. An updated Sonarr 5 goes on answering over the API
// of Sonarr 4 with other episode numbers, and not every call can notice it.
const keepFor = time.Minute

// Connect is app's server at address. apis are the versions to look for, the newest
// first.
func Connect(app, address string, key masked.Secret, client *http.Client, opts []httpclient.Option, apis ...arrapi.API) (*Server, error) {
	if err := checkKey(key.Reveal()); err != nil {
		return nil, err
	}
	service, err := rest.New(address, client, func(r *http.Request) { r.Header.Set("X-Api-Key", key.Reveal()) })
	if err != nil {
		return nil, err
	}
	service.Retry, service.Max = opts, maxAnswer
	return &Server{rest: service, app: app, apis: apis}, nil
}

func checkKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w is empty", arrapi.ErrKey)
	}
	for i := range len(key) {
		if key[i] < 0x21 || key[i] > 0x7e {
			return fmt.Errorf("%w holds a space or a character that cannot be printed", arrapi.ErrKey)
		}
	}
	return nil
}

// Unencrypted reports whether the key crosses a network in the clear.
func (s *Server) Unencrypted() bool { return s.rest.Unencrypted() }

// Status is the answer that says which server it is.
type Status struct {
	StartTime    time.Time `json:"startTime"`
	AppName      string    `json:"appName"`
	InstanceName string    `json:"instanceName"`
	Version      string    `json:"version"`
	AppData      string    `json:"appData"`
}

// Info asks the server which one it is, and keeps the answer for the other calls.
func (s *Server) Info(ctx context.Context) (arrapi.Info, error) {
	info, err := s.find(ctx)
	if err != nil {
		return arrapi.Info{}, err
	}
	return info.Info, nil
}

func (s *Server) find(ctx context.Context) (*known, error) {
	info, err := s.status(ctx, s.apis[0])
	for _, api := range s.apis[1:] {
		if statusOf(err) == http.StatusNotFound {
			info, err = s.status(ctx, api)
		}
	}
	s.kept.Store(info) // nil after an error
	return info, err
}

func (s *Server) status(ctx context.Context, api arrapi.API) (*known, error) {
	r := rest.Request{Route: "/api/" + string(api) + "/system/status"}
	var w *Status
	if err := s.rest.Do(ctx, r, &w); err != nil {
		return nil, err
	}
	if flaw := s.judge(api, w); flaw != (Flaw{}) {
		return nil, unusable(r, flaw)
	}
	info := arrapi.Info{Version: w.Version, API: api, Name: w.InstanceName, Started: w.StartTime, DataFolder: w.AppData}
	return &known{at: time.Now(), Info: info}, nil
}

const version = "/version"

// judge says why w is no answer of a server that is read over api.
func (s *Server) judge(api arrapi.API, w *Status) Flaw {
	switch {
	case w == nil || w.AppName == "":
		return Flaw{"/appName", "it is missing; is the address right?"}
	case !strings.EqualFold(w.AppName, s.app):
		return Flaw{"/appName", "it is another app than " + s.app}
	case w.Version == "":
		return Flaw{version, "it is missing"}
	case s.app == Sonarr && api == arrapi.APIv5 && strings.HasPrefix(w.Version, "4."):
		return Flaw{version, "it is Sonarr 4, which has no /api/v5; does a proxy change the path?"}
	case s.app == Sonarr && api == arrapi.APIv3 && !strings.HasPrefix(w.Version, "4."):
		// Over its API v3, Sonarr 5 sends the numbers of any episode order as if
		// they were the aired ones.
		return Flaw{version, "it is not Sonarr 4, and /api/v5 answers 404; does a proxy hide it?"}
	}
	return Flaw{}
}

// Talk is one call's view of the server.
type Talk struct {
	server *Server
	info   *known
	err    error // why it is not known who answers; info is nil then
}

// Ask gives what is known of the server and asks it if nothing is, or not lately. An
// error comes out of the call the Talk is used for.
func (s *Server) Ask(ctx context.Context) Talk {
	if info := s.kept.Load(); info != nil && time.Since(info.at) < keepFor {
		return Talk{server: s, info: info}
	}
	return s.AskAfresh(ctx)
}

// AskAfresh asks in any case, for a call that costs something.
func (s *Server) AskAfresh(ctx context.Context) Talk {
	info, err := s.find(ctx)
	return Talk{server: s, info: info, err: err}
}

// Speaks reports whether api is the version to speak.
func (t Talk) Speaks(api arrapi.API) bool { return t.err == nil && t.info.API == api }

// do sends r, whose route begins behind /api/v3. After any failure the next call
// asks again who answers: an update always takes the server away for a moment, or
// makes an answer not fit. Of two calls at once only the one that used what is kept
// drops it.
func (t Talk) do(ctx context.Context, r *rest.Request, out any) error {
	switch {
	case t.err != nil && (r.Once || r.Method == http.MethodPost):
		return fmt.Errorf("%w: %w", rest.ErrNotSent, t.err) // only the question who answers was
	case t.err != nil:
		return t.err
	}
	r.Route = "/api/" + string(t.info.API) + r.Route
	err := t.server.rest.Do(ctx, *r, out)
	if err != nil {
		t.forget()
	}
	return err
}

func (t Talk) forget() { t.server.kept.CompareAndSwap(t.info, nil) }

func (t Talk) unusable(r rest.Request, f Flaw) error {
	t.forget()
	return unusable(r, f)
}

// gone reports whether err is the server's own word that it has no such thing: a 404,
// and the same server still answers. Any other 404 can be a proxy's, or that of a
// server that was changed.
func (t Talk) gone(ctx context.Context, err error) bool {
	if statusOf(err) != http.StatusNotFound || t.err != nil {
		return false
	}
	now, err := t.server.Info(ctx)
	return err == nil && now.API == t.info.API && now.Version == t.info.Version
}

// Flaw is what makes an answer unusable although it is JSON of the right shape:
// nothing a server writes. The zero Flaw is none.
type Flaw struct{ Field, Text string }

// Missing is a row without what it is known by. A row that was left out for that
// would look as if the server had it no more.
func Missing(field string) Flaw { return Flaw{field, "it is missing"} }

func unusable(r rest.Request, f Flaw) error {
	return fmt.Errorf("%s %s: %w", cmp.Or(r.Method, http.MethodGet), r.Route, rest.NewAnswerError(f.Field, f.Text))
}

// Refuse is an argument a call does not take.
func Refuse(argument, rule string) error {
	return fmt.Errorf("%w: %s %s", arrapi.ErrArgument, argument, rule)
}

// CheckID refuses an id no server gives.
func CheckID(what string, id int) error {
	if id < 1 {
		return Refuse(what, "must be 1 or more")
	}
	return nil
}

func statusOf(err error) int {
	if e, ok := errors.AsType[*httpclient.StatusError](err); ok {
		return e.Code
	}
	return 0
}
