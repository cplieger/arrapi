package sonarr

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"unicode"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
)

// httpclientPath is the module path whose exported error types must not be reachable
// from an error arrapi returns.
const httpclientPath = "github.com/cplieger/go/httpclient/v2"

// httpclientErrorType is err's own type name when it is an exported type httpclient
// declares, and "" otherwise.
func httpclientErrorType(err error) string {
	t := reflect.TypeOf(err)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.PkgPath() != httpclientPath || t.Name() == "" {
		return ""
	}
	if !unicode.IsUpper([]rune(t.Name())[0]) {
		return ""
	}
	return t.Name()
}

// holdsType reports whether errors.As reaches a T in err's tree.
func holdsType[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}

// TestErrorSurfaceReachesNoHTTPClientType pins the promise docs/request-behavior.md
// makes: an httpclient type appears in WithObserver's parameter alone, so no error
// arrapi returns reaches one through errors.As. The three named checks cover the
// exported error types httpclient v2 declares, a cause it boxed out of the printable
// chain included, since a boxed cause answers errors.As alone; the walk over the tree
// covers any other exported httpclient type standing in the printable chain, so an
// exported type a later release adds and boxes needs its own named check in this file
// and in radarr/errorsurface_test.go, which carries the same list over radarr's paths.
//
// Two residents of the tree are deliberately out of scope. httpclient's marks, which
// carry the transient, attempt-timeout and cause classification arrapi reads, are
// unexported, so no errors.As can name them. And an error a caller's own CheckRedirect
// returns is passed back as the caller's own value, which
// TestCallerPolicyStillRefusesMore pins, so a caller handing arrapi an
// *httpclient.RedirectRefusedError gets it back.
func TestErrorSurfaceReachesNoHTTPClientType(t *testing.T) {
	for name, tc := range map[string]struct {
		run  func(*testing.T) error
		want func(error) bool
	}{
		"a 500 answer": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on(v4Series, ans(http.StatusInternalServerError, v4, `{"message":"boom"}`))
			_, err := newClient(t, f, WithMaxAttempts(1)).Series(t.Context())
			return err
		}, holdsType[*arrapi.StatusError]},
		"a body over its cap": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("GET /api/v3/mediacover/41/poster-250.jpg", file(200, v4, "image/jpeg", strings.Repeat("x", 2<<20+1)))
			_, _, err := newClient(t, f).MediaCover(t.Context(), 41, "poster-250.jpg", 2<<20)
			return err
		}, holdsType[*arrapi.ResponseTooLargeError]},
		"a malformed body": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on(v4Series, ans(200, v4, `{"not":`))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.DecodeError]},
		"a cross-origin redirect on a read": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on(v4Series, redirect(v4, "http://elsewhere.test/api/v3/series"))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.RedirectRefusedError]},
		"the sixth redirect on a read": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on(v4Series, redirect(v4, "/hop"))
			f.on("GET /hop", redirect(v4, "/hop"))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.RedirectRefusedError]},
		"a status answer naming Radarr": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("GET /api/v3/system/status", ans(200, v4, statusBody("Radarr", vRadarr)))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.UnsupportedAPIError]},
		"a status answer without the version header": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("GET /api/v3/system/status", ans(200, "", statusBody("Sonarr", v4)))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.UnsupportedAPIError]},
		"a status path answering a web page": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("GET /api/v3/system/status", file(200, v4, "text/html", "<html></html>"))
			_, err := newClient(t, f).Series(t.Context())
			return err
		}, holdsType[*arrapi.DecodeError]},
		"an answer from another version": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			c := newClient(t, f)
			cached(t, c, f)
			f.on(v4Series, ans(200, v5, v4SeriesList))
			_, err := c.Series(t.Context())
			return err
		}, holdsType[*arrapi.ServerChangedError]},
		"a check whose first hop is refused cross-origin": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("GET /api", redirect("", "http://elsewhere.test/api"))
			_, err := checkVia(t, f, fakeBase, testKey)
			return err
		}, holdsType[*arrapi.CheckError]},
		"a grab the server refused in its own words": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on("POST /api/v3/release", ans(http.StatusNotFound, v4, `{"message":"Couldn't find requested release in cache, try searching again"}`))
			return newClient(t, f).Grab(t.Context(), "g-1", 3)
		}, holdsType[*arrapi.GrabError]},
		"a refused dial on a command": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			d := &refusingDialer{}
			f.on("GET /api/v3/system/status", then(func() { d.refuse.Store(true) }, ans(200, v4, statusBody("Sonarr", v4))))
			return liveClient(t, f, WithHTTPClient(d.client())).RescanSeries(t.Context(), 7)
		}, func(err error) bool { return errors.Is(err, arrapi.ErrCommandNotSent) }},
		"a refused dial on a read": {func(t *testing.T) error {
			f := newFake().sonarr4(v4)
			f.on(v4Series, dialFails)
			_, err := newClient(t, f, WithMaxAttempts(1)).Series(t.Context())
			return err
		}, func(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.run(t)
			if err == nil {
				t.Fatal("the call succeeded, want the error this case names")
			}
			if !tc.want(err) {
				t.Fatalf("err = %v, not the error this case names", err)
			}
			if _, ok := errors.AsType[*httpclient.StatusError](err); ok {
				t.Errorf("errors.As(*httpclient.StatusError) = true: %v", err)
			}
			if _, ok := errors.AsType[*httpclient.ResponseTooLargeError](err); ok {
				t.Errorf("errors.As(*httpclient.ResponseTooLargeError) = true: %v", err)
			}
			if _, ok := errors.AsType[*httpclient.RedirectRefusedError](err); ok {
				t.Errorf("errors.As(*httpclient.RedirectRefusedError) = true: %v", err)
			}
			for _, e := range errorTree(err) {
				if typeName := httpclientErrorType(e); typeName != "" {
					t.Errorf("the error tree holds httpclient.%s: %v", typeName, err)
				}
			}
		})
	}
}
