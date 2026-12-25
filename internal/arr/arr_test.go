package arr

import (
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/arrtest"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/go/outbound/rest"
)

const testKey = "test-key-5d1c"

func connect(t *testing.T, s *arrtest.Server, app string, apis ...arrapi.API) *Server {
	t.Helper()
	c, err := Connect(app, s.URL, masked.NewSecret(testKey), httpclient.New(10*time.Second),
		[]httpclient.Option{httpclient.WithBaseDelay(time.Millisecond)}, apis...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sonarr(t *testing.T, s *arrtest.Server) *Server {
	return connect(t, s, Sonarr, arrapi.APIv5, arrapi.APIv3)
}

const (
	statusV5 = "GET /api/v5/system/status"
	statusV3 = "GET /api/v3/system/status"
)

func sonarr4(t *testing.T, s *arrtest.Server) {
	s.On(statusV5, arrtest.NotFound(t, "sonarr/v4-api-v3/v5-system-status-404"))
	s.On(statusV3, arrtest.File(t, "sonarr/v4-api-v3/system-status.json"))
}

func sonarr5(t *testing.T, s *arrtest.Server) {
	s.On(statusV5, arrtest.File(t, "sonarr/v5-api-v5/system-status.json"))
	s.On(statusV3, arrtest.File(t, "sonarr/v5-api-v3-refusal/system-status.json"))
}

func wantSent(t *testing.T, s *arrtest.Server, want ...string) {
	t.Helper()
	if got := s.Sent(); !slices.Equal(got, want) {
		t.Errorf("sent\n  %q\nwant\n  %q", got, want)
	}
}

// field is the Field of the *rest.AnswerError in err, "none" without one.
func field(err error) string {
	if e, ok := errors.AsType[*rest.AnswerError](err); ok {
		return e.Field
	}
	return "none"
}

func TestInfoSaysWhichServerItIs(t *testing.T) {
	for _, tc := range []struct {
		name string
		app  string
		apis []arrapi.API
		dir  string
		want arrapi.Info
		sent []string
	}{
		{"Sonarr 5", Sonarr, []arrapi.API{arrapi.APIv5, arrapi.APIv3}, "sonarr/v5-api-v5", arrapi.Info{Version: "5.0.0.2941", API: arrapi.APIv5, Name: "Sonarr upstairs"}, []string{statusV5}},
		{"Sonarr 4", Sonarr, []arrapi.API{arrapi.APIv5, arrapi.APIv3}, "sonarr/v4-api-v3", arrapi.Info{Version: "4.0.20.3014", API: arrapi.APIv3, Name: "Sonarr upstairs"}, []string{statusV5, statusV3}},
		{"Radarr", Radarr, []arrapi.API{arrapi.APIv3}, "radarr/api-v3", arrapi.Info{Version: "6.4.4.10685", API: arrapi.APIv3, Name: "Radarr upstairs"}, []string{statusV3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := arrtest.New(t)
			s.On(statusV5, arrtest.Status(404))
			s.On(tc.sent[len(tc.sent)-1], arrtest.File(t, "built/"+tc.dir+"/system-status.json"))
			tc.want.Started, tc.want.DataFolder = time.Date(2001, 1, 2, 3, 4, 5, 0, time.UTC), "/config"
			c := connect(t, s, tc.app, tc.apis...)
			for range 2 { // it asks each time
				if got, err := c.Info(t.Context()); err != nil || got != tc.want {
					t.Fatalf("Info = %+v, %v; want %+v", got, err, tc.want)
				}
				wantSent(t, s, tc.sent...)
			}
			// The recorded answer holds the name and the version alone.
			s.On(tc.sent[len(tc.sent)-1], arrtest.File(t, ""+tc.dir+"/system-status.json"))
			if got, err := c.Info(t.Context()); err != nil || got != (arrapi.Info{Version: tc.want.Version, API: tc.want.API}) {
				t.Errorf("Info = %+v, %v", got, err)
			}
		})
	}
}

// TestInfoRefusesAnotherServer is what somebody sees who checks an address and a key
// before saving them.
func TestInfoRefusesAnotherServer(t *testing.T) {
	const version = `"version":"4.0.1.2"}`
	for name, tc := range map[string]struct {
		v5, v3 arrtest.Answer
		field  string
		status int
	}{
		"another app":             {v5: arrtest.OK(`{"appName":"Radarr",` + version), field: "/appName"},
		"no app":                  {v5: arrtest.OK(`{` + version), field: "/appName"},
		"null":                    {v5: arrtest.OK(`null`), field: "/appName"},
		"no version":              {v5: arrtest.OK(`{"appName":"sonarr"}`), field: "/version"},
		"a sign-in page":          {v5: arrtest.OK(`<html>`), field: ""},
		"cut":                     {v5: arrtest.OK(`{"appName":"Son`), field: ""},
		"a wrong key":             {v5: arrtest.Status(401), status: 401},
		"a wrong key of Sonarr 4": {v5: arrtest.Status(404), v3: arrtest.Status(401), status: 401},
		"a wrong path":            {v5: arrtest.Status(404), v3: arrtest.Status(404), status: 404},
		"Sonarr 3":                {v5: arrtest.Status(404), v3: arrtest.OK(`{"appName":"Sonarr","version":"3.0.10.1567"}`), field: "/version"},
		"Sonarr 5 with /api/v5 hidden": {
			v5: arrtest.Status(404), v3: arrtest.File(t, "sonarr/v5-api-v3-refusal/system-status.json"), field: "/version",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := arrtest.New(t)
			s.On(statusV5, tc.v5)
			s.On(statusV3, tc.v3)
			got, err := sonarr(t, s).Info(t.Context())
			if err == nil || got != (arrapi.Info{}) || statusOf(err) != tc.status || tc.status == 0 && field(err) != tc.field {
				t.Errorf("Info = %+v, %v; want status %d or a *rest.AnswerError at %q", got, err, tc.status, tc.field)
			}
		})
	}
}

func TestConnectRefusesBadInput(t *testing.T) {
	for _, tc := range []struct {
		address, key string
		want         error
	}{
		{"sonarr.example:8989", testKey, rest.ErrAddress},
		{"http://user:pass@sonarr.example", testKey, rest.ErrAddress},
		{"http://sonarr.example?apikey=x", testKey, rest.ErrAddress},
		{"http://sonarr.example", "", arrapi.ErrKey},
		{"http://sonarr.example", "a b", arrapi.ErrKey},
		{"http://sonarr.example", "a\nb", arrapi.ErrKey},
		{"http://sonarr.example", "ké", arrapi.ErrKey},
	} {
		_, err := Connect(Sonarr, tc.address, masked.NewSecret(tc.key), http.DefaultClient, nil, arrapi.APIv5)
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "example") || tc.key != "" && strings.Contains(err.Error(), tc.key) {
			t.Errorf("%s with key %q: %v, want %v", tc.address, tc.key, err, tc.want)
		}
	}
}

// TestTheVersionIsKept follows one client through an update from Sonarr 4 to 5 and
// back: it asks once, and again after a call that failed.
func TestTheVersionIsKept(t *testing.T) {
	const tagsV3, tagsV5 = "GET /api/v3/tag", "GET /api/v5/tag"
	s := arrtest.New(t)
	sonarr4(t, s)
	s.On(tagsV3, arrtest.OK("[]"))
	c := sonarr(t, s)
	read := func() error { _, err := Tags(t.Context(), c.Ask(t.Context())); return err }
	for range 2 {
		if err := read(); err != nil {
			t.Fatal(err)
		}
	}
	wantSent(t, s, statusV5, statusV3, tagsV3, tagsV3)

	for name, answer := range map[string]arrtest.Answer{
		"no such route": arrtest.Status(404), "a page": arrtest.OK("<html>"), "null": arrtest.OK("null"),
		"another shape": arrtest.OK(`{"tags":[]}`), "a row without its id": arrtest.OK(`[{"label":"x"}]`), "the server is away": arrtest.Status(501),
	} {
		s.On(tagsV3, answer, arrtest.OK("[]"))
		if err := read(); err == nil {
			t.Errorf("%s: no error", name)
		}
		wantSent(t, s, tagsV3) // the call it happens in only fails
		if err := read(); err != nil {
			t.Error(err)
		}
		wantSent(t, s, statusV5, statusV3, tagsV3)
	}

	sonarr5(t, s)
	s.On(tagsV3, arrtest.Status(404))
	s.On(tagsV5, arrtest.OK("[]"))
	if read() == nil || read() != nil || read() != nil {
		t.Error("want one failed call after an update, and then none")
	}
	wantSent(t, s, tagsV3, statusV5, tagsV5, tagsV5)
}

// TestTheVersionIsAskedAgainAfterAWhile: an updated Sonarr 5 answers over the old API
// too, so no call fails.
func TestTheVersionIsAskedAgainAfterAWhile(t *testing.T) {
	s := arrtest.New(t)
	sonarr4(t, s)
	c := sonarr(t, s)
	c.Ask(t.Context())
	sonarr5(t, s)
	if !c.Ask(t.Context()).Speaks(arrapi.APIv3) {
		t.Error("asked again at once")
	}
	old := *c.kept.Load()
	old.at = old.at.Add(-keepFor)
	c.kept.Store(&old)
	if !c.Ask(t.Context()).Speaks(arrapi.APIv5) {
		t.Error("the update was not noticed after a while")
	}
}

// TestInfoIsWhatTheOtherCallsGoBy: asking afresh notices an update no call failed at.
func TestInfoIsWhatTheOtherCallsGoBy(t *testing.T) {
	s := arrtest.New(t)
	sonarr4(t, s)
	c := sonarr(t, s)
	if !c.Ask(t.Context()).Speaks(arrapi.APIv3) {
		t.Error("want API v3 from Sonarr 4")
	}
	sonarr5(t, s)
	if _, err := c.Info(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !c.Ask(t.Context()).Speaks(arrapi.APIv5) {
		t.Error("want API v5 after Info found Sonarr 5")
	}
	s.On(statusV5, arrtest.Status(501))
	if _, err := c.Info(t.Context()); err == nil || c.Ask(t.Context()).err == nil {
		t.Error("a failed Info leaves the old server in use")
	}
}

// TestALateFailureKeepsTheNewServer: a call that began before an update and fails
// after it does not drop what another call found out since.
func TestALateFailureKeepsTheNewServer(t *testing.T) {
	s := arrtest.New(t)
	sonarr4(t, s)
	c := sonarr(t, s)
	old := c.Ask(t.Context())
	sonarr5(t, s)
	if _, err := c.Info(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.On("GET /api/v3/tag", arrtest.Status(404))
	if _, err := Tags(t.Context(), old); err == nil {
		t.Error("want the 404")
	}
	s.Sent()
	if !c.Ask(t.Context()).Speaks(arrapi.APIv5) || len(s.Sent()) != 0 {
		t.Error("the late failure dropped the new server")
	}
}

// TestManyAtOnce is for the race detector: calls that ask, fail and ask again together.
func TestManyAtOnce(t *testing.T) {
	s := arrtest.New(t)
	sonarr5(t, s)
	s.On("GET /api/v5/tag", arrtest.Status(404), arrtest.OK("[]"), arrtest.Status(404), arrtest.OK("[]"))
	c := sonarr(t, s)
	var failed atomic.Int32
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for range 5 {
				if _, err := Tags(t.Context(), c.Ask(t.Context())); err != nil {
					failed.Add(1)
				}
			}
		})
	}
	all.Wait()
	if failed.Load() != 2 {
		t.Errorf("%d calls failed, want the two the server refused", failed.Load())
	}
}

func TestTheKeyStandsInTheHeaderAlone(t *testing.T) {
	s := arrtest.New(t)
	s.On(statusV3, arrtest.File(t, "radarr/api-v3/system-status.json"))
	s.On("GET /api/v3/tag", arrtest.Answer{Status: 500, Body: "echo " + testKey})
	c := connect(t, s, Radarr, arrapi.APIv3)
	_, err := Tags(t.Context(), c.Ask(t.Context()))
	if err == nil || strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("err = %v, want one without key and address", err)
	}
	if got := s.Sent(); len(got) != 4 || slices.ContainsFunc(got, func(r string) bool { return strings.Contains(r, testKey) }) {
		t.Errorf("sent %q, want the question and three tries", got)
	}
	if got := s.Keys(); slices.ContainsFunc(got, func(k string) bool { return k != testKey }) {
		t.Errorf("keys = %q", got)
	}
}

// TestGone: only the server's own word makes a thing gone.
func TestGone(t *testing.T) {
	type row struct {
		ID int `json:"id"`
	}
	read := func(w *row) (int, Flaw) { return w.ID, Flaw{} }
	idOf := func(w *row) int { return w.ID }
	const thing = "GET /api/v5/series/7"
	for name, tc := range map[string]struct {
		thing, status arrtest.Answer
		found, gone   bool
	}{
		"there":                       {thing: arrtest.OK(`{"id":7}`), found: true},
		"gone":                        {thing: arrtest.NotFound(t, "sonarr/v5-api-v5/series-404"), status: arrtest.File(t, "sonarr/v5-api-v5/system-status.json"), gone: true},
		"the server is another now":   {thing: arrtest.Status(404), status: arrtest.OK(`{"appName":"Sonarr","version":"5.0.1.0"}`)},
		"a proxy with nothing behind": {thing: arrtest.Status(404), status: arrtest.Status(502)},
		"refused":                     {thing: arrtest.Status(403)},
		"another one":                 {thing: arrtest.OK(`{"id":8}`)},
		"one without an id":           {thing: arrtest.OK(`{"title":"x"}`)},
		"null":                        {thing: arrtest.OK(`null`)},
	} {
		t.Run(name, func(t *testing.T) {
			s := arrtest.New(t)
			s.On(statusV5, arrtest.File(t, "sonarr/v5-api-v5/system-status.json"), tc.status)
			s.On(thing, tc.thing)
			c := sonarr(t, s)
			id, found, err := One(t.Context(), c.Ask(t.Context()), "/series", 7, read, idOf)
			if found != tc.found || found && id != 7 || (err == nil) != (tc.found || tc.gone) {
				t.Errorf("= %d, %t, %v; want found %t, gone %t", id, found, err, tc.found, tc.gone)
			}
		})
	}
}

func TestPoster(t *testing.T) {
	const poster, png = "GET /api/v5/mediacover/7/poster.jpg", "\x89PNG\r\n\x1a\n"
	for name, tc := range map[string]struct {
		answer arrtest.Answer
		want   string
		fails  bool
	}{
		"a picture":         {answer: arrtest.OK("\xff\xd8\xff"), want: "image/jpeg"},
		"named .jpg, a png": {answer: arrtest.OK(png), want: "image/png"},
		"none":              {answer: arrtest.Status(404)},
		"a page":            {answer: arrtest.OK("<html>sign in</html>"), fails: true},
		"empty":             {answer: arrtest.OK(""), fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := arrtest.New(t)
			sonarr5(t, s)
			s.On(poster, tc.answer)
			got, found, err := Poster(t.Context(), sonarr(t, s).Ask(t.Context()), 7)
			if (err != nil) != tc.fails || found != (tc.want != "") || got.ContentType != tc.want || found && string(got.Data) != tc.answer.Body {
				t.Errorf("Poster = %+v, %t, %v", got, found, err)
			}
		})
	}
}

const (
	grab    = "POST /api/v5/release"
	command = "POST /api/v5/command"
)

func TestRescanIsSentOnce(t *testing.T) {
	s := arrtest.New(t)
	sonarr5(t, s)
	c := sonarr(t, s)
	rescan := func() error { return Rescan(t.Context(), c, "RescanSeries", "seriesId", 41) }
	s.On(command, arrtest.Answer{Status: 201, Body: `{"id":5,"name":"RescanSeries","status":"queued"}`})
	if err := rescan(); err != nil {
		t.Fatal(err)
	}
	if got := s.Bodies(); len(got) != 1 || got[0] != `{"name":"RescanSeries","seriesId":41}` && got[0] != `{"seriesId":41,"name":"RescanSeries"}` {
		t.Errorf("bodies = %q", got)
	}
	for name, answer := range map[string]arrtest.Answer{
		"a server that is away": arrtest.Status(503), "a page": arrtest.OK("<html>"), "an answer without an id": arrtest.OK("{}"),
		"a redirect": {Status: 307, Location: "/sonarr/api/v5/command"}, "a break": {Break: true},
	} {
		s.On(command, answer)
		s.Sent()
		err := rescan()
		if err == nil || errors.Is(err, rest.ErrNotSent) {
			t.Errorf("%s: %v, want an error that leaves open what happened", name, err)
		}
		if n := len(slices.DeleteFunc(s.Sent(), func(r string) bool { return r != command })); n != 1 {
			t.Errorf("%s: sent %d times", name, n)
		}
	}
	s.Sent()
	if err := Rescan(t.Context(), c, "RescanSeries", "seriesId", 0); !errors.Is(err, arrapi.ErrArgument) || len(s.Sent()) != 0 {
		t.Errorf("id 0: %v", err)
	}
}

// TestGrab: a refusal says that nothing was grabbed, and so does ErrNotSent. Every
// other failure leaves it open.
func TestGrab(t *testing.T) {
	const (
		open = iota
		refusal
		notSent
		none
	)
	// The servers write the message first and then where in their code it happened,
	// which is longer than the 4 KiB rest keeps, and an apostrophe as \u0027.
	said := func(status int, message string) arrtest.Answer {
		return arrtest.Answer{Status: status, Body: `{"message":"` + strings.ReplaceAll(message, "'", `\u0027`) + `","description":"` + strings.Repeat("at NzbDrone.Core ", 500) + `"}`}
	}
	for name, tc := range map[string]struct {
		answer, status arrtest.Answer
		want           int
		reason         arrapi.GrabReason
	}{
		"done":                    {answer: arrtest.OK(`{"guid":"g-1","indexerId":3}`), want: none},
		"not in the cache":        {answer: said(404, "Couldn't find requested release in cache, try searching again"), want: refusal, reason: arrapi.GrabNotCached},
		"no episodes":             {answer: said(404, "Unable to parse episodes in the release, will need to be manually provided"), want: refusal, reason: arrapi.GrabUnmapped},
		"no series":               {answer: said(404, "Unable to find matching series and episodes, will need to be manually provided"), want: refusal, reason: arrapi.GrabUnmapped},
		"the indexer failed":      {answer: said(409, "Getting release from indexer failed"), want: refusal, reason: arrapi.GrabUnavailable},
		"the indexer failed, why": {answer: said(409, "Getting release from indexer failed: 'magnet:?tr=PASSKEY0451'"), want: refusal, reason: arrapi.GrabUnavailable},
		"a proxy's 404":           {answer: arrtest.Answer{Status: 404, Body: "Not Found"}, want: refusal},
		"another conflict":        {answer: said(409, "constraint failed"), want: refusal},
		"a wrong key":             {answer: arrtest.Status(401), want: refusal},
		"a redirect":              {answer: arrtest.Answer{Status: 307, Location: "/sonarr/api/v5/release"}, want: refusal},
		"the server failed":       {answer: said(500, "Couldn't find requested release in cache"), want: open},
		"a proxy gave up":         {answer: arrtest.Status(504), want: open},
		"a proxy's time was over": {answer: arrtest.Status(408), want: open},
		"a break":                 {answer: arrtest.Answer{Break: true}, want: open},
		"a page":                  {answer: arrtest.OK("<html>"), want: open},
		"another answer":          {answer: arrtest.OK("{}"), want: open},
		"another release":         {answer: arrtest.OK(`{"guid":"g-2","indexerId":3}`), want: open},
		"nobody knows the server": {status: arrtest.Status(503), want: notSent},
	} {
		t.Run(name, func(t *testing.T) {
			s := arrtest.New(t)
			sonarr5(t, s)
			if tc.status.Status != 0 {
				s.On(statusV5, tc.status)
			}
			s.On(grab, tc.answer)
			err := Grab(t.Context(), sonarr(t, s), "g-1", 3)
			got, reason := open, arrapi.GrabReason(0)
			if e, ok := errors.AsType[*arrapi.GrabError](err); ok {
				got, reason = refusal, e.Reason
			}
			switch {
			case err == nil:
				got = none
			case errors.Is(err, rest.ErrNotSent):
				got = notSent
			}
			if got != tc.want || reason != tc.reason {
				t.Errorf("Grab = %v; is %d with reason %d, want %d with %d", err, got, reason, tc.want, tc.reason)
			}
			if err != nil && (strings.Contains(err.Error(), "PASSKEY") || strings.Contains(err.Error(), "g-1")) {
				t.Errorf("%v holds the answer or the argument", err)
			}
			want := 1
			if tc.want == notSent {
				want = 0
			}
			if n := len(slices.DeleteFunc(s.Sent(), func(r string) bool { return r != grab })); n != want {
				t.Errorf("sent %d times, want %d", n, want)
			}
			if want == 1 && s.Bodies()[0] != `{"guid":"g-1","indexerId":3}` {
				t.Errorf("body = %s", s.Bodies()[0])
			}
		})
	}
}

func TestGrabRefusesBadInputUnsent(t *testing.T) {
	s := arrtest.New(t)
	c := sonarr(t, s)
	if err := Grab(t.Context(), c, "", 3); !errors.Is(err, arrapi.ErrArgument) {
		t.Error(err)
	}
	if err := Grab(t.Context(), c, "g-1", 0); !errors.Is(err, arrapi.ErrArgument) {
		t.Error(err)
	}
	wantSent(t, s)
}

// TestNothingListenedIsNotSent: no connection, so certainly no grab.
func TestNothingListenedIsNotSent(t *testing.T) {
	s := arrtest.New(t)
	sonarr5(t, s)
	c := sonarr(t, s)
	c.Ask(t.Context())
	gone, err := Connect(Sonarr, "http://127.0.0.1:1", masked.NewSecret(testKey), httpclient.New(time.Second), nil, arrapi.APIv5)
	if err != nil {
		t.Fatal(err)
	}
	gone.kept.Store(c.kept.Load())
	if err := Grab(t.Context(), gone, "g-1", 3); !errors.Is(err, rest.ErrNotSent) {
		t.Errorf("Grab = %v, want ErrNotSent", err)
	}
}

func TestAnEndedContextSendsNothing(t *testing.T) {
	s := arrtest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Tags(ctx, sonarr(t, s).Ask(ctx)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	wantSent(t, s)
}

func TestRowsRefuseNull(t *testing.T) {
	type doc struct {
		Tags  Rows[int]      `json:"tags"`
		Inner Rows[TitleRow] `json:"inner"`
	}
	for text, ok := range map[string]bool{
		`{"tags":[1,2],"inner":[{"title":"a"}]}`: true, `{"tags":null}`: true, `{}`: true, `{"tags":[]}`: true,
		`{"tags":[3,null]}`: false, `{"inner":[null]}`: false, `{"tags":{}}`: false, `{"tags":["1"]}`: false,
	} {
		var d doc
		if err := json.Unmarshal([]byte(text), &d); (err == nil) != ok {
			t.Errorf("%s: %v, want fine %t", text, err, ok)
		}
	}
}

// A value outside its set comes as a number; one such row must not cost the list.
func TestWord(t *testing.T) {
	for text, want := range map[string]Word{
		`"grabbed"`: "grabbed", `"gr\u0061bbed"`: "grabbed", `""`: "", `3`: "", `-1`: "", `1e999`: "", `null`: "",
	} {
		w := Word("old")
		if err := json.Unmarshal([]byte(text), &w); err != nil || w != want {
			t.Errorf("%s = %q, %v; want %q", text, w, err, want)
		}
	}
	for _, text := range []string{`{}`, `["grabbed"]`, `true`} {
		var w Word
		if err := json.Unmarshal([]byte(text), &w); err == nil {
			t.Errorf("%s = %q, want an error: no server writes that", text, w)
		}
	}
}

func FuzzWord(f *testing.F) {
	for _, s := range []string{`"grabbed"`, `7`, `null`, `{}`, `"\ud800"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var w Word
		if err := json.Unmarshal([]byte(s), &w); err == nil && w != "" && !strings.HasPrefix(strings.TrimSpace(s), `"`) {
			t.Errorf("%q = %q from no text", s, w)
		}
	})
}

func TestLanguages(t *testing.T) {
	for text, want := range map[string][]string{
		`{"audioLanguages":"jpn/ ENG /und//jpn"}`: {"jpn", "eng", "jpn"},
		`{"audioLanguages":"und// UND /"}`:        nil,
		`{"audioLanguages":null}`:                 nil,
		`{"audioStreams":[{"language":"jpn"},{"language":" ENG "},{"language":null},{},{"language":"und"},{"language":"jpn"}]}`: {"jpn", "eng", "jpn"},
		`{"audioLanguages":"jpn/eng","audioStreams":[{"language":"jpn"},{"language":"eng"}]}`:                                   {"jpn", "eng"}, // Radarr
		`{"audioStreams":[{"language":"jpn/eng"}]}`:                                                                             {"jpn/eng"},
	} {
		var m MediaInfoRow
		if err := json.Unmarshal([]byte(text), &m); err != nil || !slices.Equal(m.languages(), want) {
			t.Errorf("%s = %q, %v; want %q", text, m.languages(), err, want)
		}
	}
}

func TestBytes(t *testing.T) {
	for in, want := range map[float64]int64{
		-1: 0, 0: 0, 0.4: 0, 0.5: 1, 1.5e9: 1_500_000_000, 1<<53 + 2: 1<<53 + 2, math.MaxInt64: math.MaxInt64, 1e308: math.MaxInt64,
	} {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestPage(t *testing.T) {
	for _, tc := range [][3]string{
		{"https://arr.example", "the-show", "https://arr.example/series/the-show"},
		{"https://arr.example/", "the-show", "https://arr.example/series/the-show"},
		{"https://arr.example/sonarr", "the-show", "https://arr.example/sonarr/series/the-show"},
		{"https://arr.example", "foo/bar", "https://arr.example/series/foo%2Fbar"},
		{"https://arr.example", "..", "https://arr.example/series/%2E%2E"},
		{"https://arr.example", ".", "https://arr.example/series/%2E"},
		{"https://arr.example", `a?b#c d"<`, "https://arr.example/series/a%3Fb%23c%20d%22%3C"},
		{"https://u:p@arr.example", "the-show", "https://arr.example/series/the-show"},
		{"http://exa%mple.com", "the-show", ""},
		{"", "the-show", ""},
		{"https://arr.example", "", ""},
	} {
		if got := Page(tc[0], "series", tc[1]); got != tc[2] {
			t.Errorf("Page(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

func FuzzPage(f *testing.F) {
	f.Add("the-show")
	f.Add("../x?y#z")
	f.Fuzz(func(t *testing.T, name string) {
		got := Page("https://arr.example", "series", name)
		rest, ok := strings.CutPrefix(got, "https://arr.example/series/")
		if name != "" && (!ok || strings.ContainsAny(rest, "/?# ") || rest == "." || rest == "..") {
			t.Errorf("Page(%q) = %q, which leaves its folder", name, got)
		}
	})
}
