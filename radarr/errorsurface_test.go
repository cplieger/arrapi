package radarr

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

// httpclientInTree is the name of the first exported httpclient error type standing in
// err's tree, walked as errors.Is walks it, and "" when none does.
func httpclientInTree(err error) string {
	if err == nil {
		return ""
	}
	if t := reflect.TypeOf(err); t != nil {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.PkgPath() == httpclientPath && t.Name() != "" && unicode.IsUpper([]rune(t.Name())[0]) {
			return t.Name()
		}
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range multi.Unwrap() {
			if name := httpclientInTree(e); name != "" {
				return name
			}
		}
		return ""
	}
	return httpclientInTree(errors.Unwrap(err))
}

// TestErrorSurfaceReachesNoHTTPClientType runs over radarr's own paths, its Check
// classification included, the checks sonarr/errorsurface_test.go documents: no error
// arrapi returns reaches an httpclient error type through errors.As. The three named
// checks list httpclient v2's exported error types as that file's do, so an exported
// type a later release adds and boxes needs its own named check in both files.
func TestErrorSurfaceReachesNoHTTPClientType(t *testing.T) {
	for name, tc := range map[string]struct {
		run  func(*testing.T) error
		want func(error) bool
	}{
		"a 500 answer": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on(movies, ans(http.StatusInternalServerError, vRadarr, `{"message":"boom"}`))
			_, err := newClient(t, f, WithMaxAttempts(1)).Movies(t.Context())
			return err
		}, holdsType[*arrapi.StatusError]},
		"a body over its cap": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on("GET /api/v3/mediacover/41/poster-250.jpg", file(200, vRadarr, "image/jpeg", strings.Repeat("x", 2<<20+1)))
			_, _, err := newClient(t, f).MediaCover(t.Context(), 41, "poster-250.jpg", 2<<20)
			return err
		}, holdsType[*arrapi.ResponseTooLargeError]},
		"a malformed body": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on(movies, ans(200, vRadarr, `{"not":`))
			_, err := newClient(t, f).Movies(t.Context())
			return err
		}, holdsType[*arrapi.DecodeError]},
		"a cross-origin redirect on a read": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on(movies, redirect(http.StatusFound, vRadarr, "http://elsewhere.test/api/v3/movie"))
			_, err := newClient(t, f).Movies(t.Context())
			return err
		}, holdsType[*arrapi.RedirectRefusedError]},
		"the sixth redirect on a read": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on(movies, redirect(http.StatusFound, vRadarr, "/hop"))
			f.on("GET /hop", redirect(http.StatusFound, vRadarr, "/hop"))
			_, err := newClient(t, f).Movies(t.Context())
			return err
		}, holdsType[*arrapi.RedirectRefusedError]},
		"a status answer naming Sonarr": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on("GET /api/v3/system/status", ans(200, vRadarr, statusBody("Sonarr", v4Sonarr)))
			_, err := newClient(t, f).Movies(t.Context())
			return err
		}, holdsType[*arrapi.UnsupportedAPIError]},
		"an answer from another version": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			c := newClient(t, f)
			cached(t, c, f)
			f.on(movies, ans(200, "6.4.5.10700", movieList))
			_, err := c.Movies(t.Context())
			return err
		}, holdsType[*arrapi.ServerChangedError]},
		"a check whose first hop is refused cross-origin": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on("GET /api", redirect(http.StatusFound, "", "http://elsewhere.test/api"))
			return checkVia(t, f, fakeBase, testKey)
		}, holdsType[*arrapi.CheckError]},
		"a grab the server refused in its own words": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on("POST /api/v3/release", ans(http.StatusNotFound, vRadarr, `{"message":"Couldn't find requested release in cache, try searching again"}`))
			return newClient(t, f).Grab(t.Context(), "g-1", 3)
		}, holdsType[*arrapi.GrabError]},
		"a refused dial on a command": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			d := &refusingDialer{}
			f.on("GET /api/v3/system/status", then(func() { d.refuse.Store(true) }, ans(200, vRadarr, statusBody("Radarr", vRadarr))))
			return liveClient(t, f, WithHTTPClient(d.client())).RescanMovie(t.Context(), 7)
		}, func(err error) bool { return errors.Is(err, arrapi.ErrCommandNotSent) }},
		"a refused dial on a read": {func(t *testing.T) error {
			f := newFake().radarr(vRadarr)
			f.on(movies, dialFails)
			_, err := newClient(t, f, WithMaxAttempts(1)).Movies(t.Context())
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
			if typeName := httpclientInTree(err); typeName != "" {
				t.Errorf("the error tree holds httpclient.%s: %v", typeName, err)
			}
		})
	}
}

// holdsType reports whether errors.As reaches a T in err's tree.
func holdsType[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}
