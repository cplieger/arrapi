package sonarr

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

// serverMarker stands for text a server writes into an error: an indexer's passkey
// in a feed URL its failure message quotes.
const serverMarker = "pk-0d1e-marker"

// jsonLog returns the buffer and the option of a logger writing every record, Debug
// included, as slog's JSON handler renders it.
func jsonLog() (*bytes.Buffer, Option) {
	var out bytes.Buffer
	return &out, WithLogger(slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

// onlyRecord returns the one JSON record of out whose message is msg.
func onlyRecord(t *testing.T, out *bytes.Buffer, msg string) map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(out.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		if rec["msg"] == msg {
			found = append(found, rec)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d records %q, want 1:\n%s", len(found), msg, out)
	}
	return found[0]
}

// wantErrorAttr checks rec's error attribute: the class by default, and an error text
// holding want with WithLoggedErrorText(true).
func wantErrorAttr(t *testing.T, rec map[string]any, class, want string, logged bool) {
	t.Helper()
	got, _ := rec["error"].(string)
	switch {
	case !logged && got != class:
		t.Errorf("%s: error = %q, want the class %q", rec["msg"], got, class)
	case logged && !strings.Contains(got, want):
		t.Errorf("%s: error = %q, want the error's text quoting %q", rec["msg"], got, want)
	}
}

var loggedErrorText = map[string]bool{"by default": false, "WithLoggedErrorText": true}

// logMode is the option of a logging mode: WithLoggedErrorText(true), or none, so the
// default mode runs on the real default.
func logMode(logged bool) Option {
	if logged {
		return WithLoggedErrorText(true)
	}
	return func(*options) {}
}

// TestReadRecordsCarryNoServerText: a read answered 503 twice writes a retry record
// and an exhaustion record, each naming the app, the path and the status; the server's
// message or body reaches neither in either logging mode, because a *arrapi.StatusError
// renders the path and the status alone and carries the server's words as fields.
func TestReadRecordsCarryNoServerText(t *testing.T) {
	answers := map[string]string{
		"the message":  `{"message":"Indexer failed: https://tracker.example/rss/` + serverMarker + `/feed"}`,
		"a plain body": "<html><body>Bad gateway at /srv/" + serverMarker + "</body></html>",
	}
	for answerName, body := range answers {
		for mode, logged := range loggedErrorText {
			t.Run(answerName+" "+mode, func(t *testing.T) {
				out, logger := jsonLog()
				f := newFake().sonarr4(v4)
				f.on(v4Series, ans(http.StatusServiceUnavailable, v4, body))
				c := newClient(t, f, WithMaxAttempts(2), logger, logMode(logged))
				if _, err := c.Series(t.Context()); err == nil {
					t.Fatal("Series succeeded on a 503")
				}
				for _, msg := range []string{"arrapi failed, retrying", "arrapi retries exhausted"} {
					rec := onlyRecord(t, out, msg)
					if rec["app"] != "Sonarr" || rec["path"] != "/api/v3/series" || rec["status"] != 503.0 {
						t.Errorf("%s: app, path, status = %v, %v, %v; want Sonarr, /api/v3/series, 503",
							msg, rec["app"], rec["path"], rec["status"])
					}
					wantErrorAttr(t, rec, "status", "arrapi: /api/v3/series: HTTP 503", logged)
				}
				if strings.Contains(out.String(), serverMarker) {
					t.Errorf("the log holds the server's text:\n%s", out)
				}
			})
		}
	}
}

// failingBody is f with the body of each answer to route failing at its first read
// with err.
type failingBody struct {
	f     *fake
	err   error
	route string
}

func (b failingBody) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := b.f.RoundTrip(req)
	if err == nil && req.Method+" "+req.URL.Path == b.route {
		resp.Body = io.NopCloser(iotest.ErrReader(b.err))
	}
	return resp, err
}

// TestCommandRecordIncludesUnclassifiedBodyReadTextOnlyInTextMode: an accepted command
// whose answer's read fails with an error httpclient leaves unclassified, quoting
// server bytes, writes one record naming the app and the path; the server's bytes
// reach it only when the client logs error text.
func TestCommandRecordIncludesUnclassifiedBodyReadTextOnlyInTextMode(t *testing.T) {
	quoted := errors.New(`stream closed by the server: debug="` + serverMarker + `"`)
	for mode, logged := range loggedErrorText {
		t.Run(mode, func(t *testing.T) {
			out, logger := jsonLog()
			f := newFake().sonarr4(v4)
			f.on(v4Command, ans(http.StatusCreated, v4, `{"id":77}`))
			rt := failingBody{f: f, route: v4Command, err: quoted}
			c := newClient(t, f, WithHTTPClient(&http.Client{Transport: rt}), logger, logMode(logged))
			if id, err := c.SeriesSearch(t.Context(), 41); id != 0 || err != nil {
				t.Fatalf("SeriesSearch = (%d, %v), want (0, nil)", id, err)
			}
			rec := onlyRecord(t, out, unreadAnswer)
			if rec["app"] != "Sonarr" || rec["path"] != "/api/v3/command" {
				t.Errorf("app, path = %v, %v; want Sonarr, /api/v3/command", rec["app"], rec["path"])
			}
			wantErrorAttr(t, rec, "transport", serverMarker, logged)
			if got := strings.Contains(out.String(), serverMarker); got != logged {
				t.Errorf("the log holds the server's text: %v, want %v:\n%s", got, logged, out)
			}
		})
	}
}

// TestDetectedRecordCarriesNoServerText: the detection record's version is the
// answer's X-Application-Version, two to four runs of digits, never the status
// body's version text, whether or not the client logs error text.
func TestDetectedRecordCarriesNoServerText(t *testing.T) {
	for mode, logged := range loggedErrorText {
		t.Run(mode, func(t *testing.T) {
			out, logger := jsonLog()
			f := newFake().sonarr4(v4)
			f.on("GET /api/v3/system/status", ans(http.StatusOK, v4, statusBody("Sonarr", v4+" "+serverMarker)))
			c := newClient(t, f, logger, logMode(logged))
			if _, err := c.Series(t.Context()); err != nil {
				t.Fatalf("Series: %v", err)
			}
			if rec := onlyRecord(t, out, "arrapi: detected"); rec["version"] != v4 {
				t.Errorf("version = %v, want the header's %s", rec["version"], v4)
			}
			if strings.Contains(out.String(), serverMarker) {
				t.Errorf("the log holds the server's text:\n%s", out)
			}
		})
	}
}

func TestLoggedErrorTextIsAnErrorValue(t *testing.T) {
	for mode, logged := range loggedErrorText {
		t.Run(mode, func(t *testing.T) {
			rec := &records{}
			f := newFake().sonarr4(v4)
			f.on(v4Series, ans(http.StatusServiceUnavailable, v4, ""))
			c := newClient(t, f, WithMaxAttempts(2), WithLogger(slog.New(rec)), logMode(logged))
			if _, err := c.Series(t.Context()); err == nil {
				t.Fatal("Series succeeded on a 503")
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			n := 0
			for _, r := range rec.recs {
				r.Attrs(func(a slog.Attr) bool {
					if a.Key != "error" {
						return true
					}
					n++
					_, isErr := a.Value.Any().(error)
					class := a.Value.Kind() == slog.KindString && a.Value.String() == "status"
					if logged && !isErr || !logged && !class {
						t.Errorf("%s: error attribute %v (%v), want %s", r.Message, a.Value, a.Value.Kind(), map[bool]string{true: "an error value", false: "the class status"}[logged])
					}
					return true
				})
			}
			if n == 0 {
				t.Fatal("no record carries an error attribute")
			}
		})
	}
}
