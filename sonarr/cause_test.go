package sonarr_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/arrtest"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
)

// A caller can end its context with another call's error, which net/http hands over as
// this call's own.
func TestKindOfACallEndedWithAnotherError(t *testing.T) {
	for name, tc := range map[string]struct {
		path string
		call func(context.Context, *sonarr.Client) error
		want arrapi.ErrorKind
	}{
		"a read":    {"/api/v5/series", func(ctx context.Context, c *sonarr.Client) error { _, err := c.Series(ctx); return err }, arrapi.KindCanceled},
		"a command": {"/api/v5/command", func(ctx context.Context, c *sonarr.Client) error { return c.RescanSeries(ctx, 1) }, arrapi.KindOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, end := context.WithCancelCause(t.Context())
			srv := arrtest.New(t, arrtest.Sonarr5)
			srv.Handle(tc.path, func(_ http.ResponseWriter, r *http.Request) {
				end(errors.Join(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, arrapi.ErrCommandNotSent))
				<-r.Context().Done()
			})
			c, err := sonarr.New(srv.URL(), masked.NewSecret("test-key"))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if err := tc.call(ctx, c); arrapi.KindOf(err) != tc.want {
				t.Errorf("KindOf(%v) = %v, want %v", err, arrapi.KindOf(err), tc.want)
			}
		})
	}
}

// A proxy's own answer to a command says nothing about whether Sonarr ran it.
func TestAProxysAnswerToACommand(t *testing.T) {
	for _, code := range []int{502, 504, 520, 524} {
		srv := arrtest.New(t, arrtest.Sonarr5)
		srv.Handle("/api/v5/release", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		c, err := sonarr.New(srv.URL(), masked.NewSecret("test-key"))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Grab(t.Context(), "guid", 1); arrapi.KindOf(err) != arrapi.KindOutcomeUnknown {
			t.Errorf("KindOf a grab with %d = %v, want %v: %v", code, arrapi.KindOf(err), arrapi.KindOutcomeUnknown, err)
		}
		c.Close()
	}
}
