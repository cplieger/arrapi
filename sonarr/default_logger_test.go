package sonarr_test

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4/arrtest"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
)

// An app that sets its default logger after it built the client gets the records there.
// No t.Parallel: it swaps the process's default.
func TestTheDefaultLoggerIsAskedForAtEachRecord(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr5)
	srv.Handle("/api/v5/series", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	c, err := sonarr.New(srv.URL(), masked.NewSecret("test-key"), sonarr.WithMaxAttempts(2), sonarr.WithBaseDelay(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	saved := slog.Default()
	t.Cleanup(func() { slog.SetDefault(saved) })
	var log strings.Builder
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if _, err := c.Series(t.Context()); err == nil {
		t.Fatal("a 503 was taken for an answer")
	}
	for _, want := range []string{"arrapi.server.detected", "arrapi.request.retrying", "arrapi.request.exhausted"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the default logger set after New lacks %q: %s", want, log.String())
		}
	}
}
