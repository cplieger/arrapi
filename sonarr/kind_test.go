package sonarr_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
)

// TestKindOfAFailedRead reads the series of a Sonarr 4 that fails in one way.
func TestKindOfAFailedRead(t *testing.T) {
	const version = "4.0.20.3014"
	elsewhere := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(elsewhere.Close)
	for name, tc := range map[string]struct {
		series http.HandlerFunc
		want   arrapi.ErrorKind
	}{
		"a body cut by the connection": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, `[{"id":1`)
		}, arrapi.KindNoAnswer},
		"a whole body of cut JSON": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `[{"id":1`)
		}, arrapi.KindBadAnswer},
		"a server that is busy": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}, arrapi.KindTransient},
		"a sign-in page elsewhere": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+"/login", http.StatusFound)
		}, arrapi.KindRedirect},
	} {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v3/system/status", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"appName":"Sonarr","version":"`+version+`"}`)
			})
			mux.HandleFunc("GET /api/v3/series", tc.series)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Application-Version", version)
				mux.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			wantKind(t, srv.URL, tc.want)
		})
	}
	t.Run("nothing listens", func(t *testing.T) {
		gone := httptest.NewServer(http.NotFoundHandler())
		gone.Close()
		wantKind(t, gone.URL, arrapi.KindNoAnswer)
	})
	t.Run("a web page at the address", func(t *testing.T) {
		page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "<html>")
		}))
		t.Cleanup(page.Close)
		wantKind(t, page.URL, arrapi.KindNotAPI)
	})
}

func wantKind(t *testing.T, url string, want arrapi.ErrorKind) {
	t.Helper()
	c, err := sonarr.New(url, masked.NewSecret("test-key"), sonarr.WithMaxAttempts(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	_, err = c.Series(t.Context())
	if got := arrapi.KindOf(fmt.Errorf("sync: %w", err)); got != want {
		t.Errorf("KindOf(%v) = %v, want %v", err, got, want)
	}
}
