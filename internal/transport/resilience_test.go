package transport_test

import (
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
)

func TestStatusErrorCarriesRetryAfter(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"seconds", "30", 30 * time.Second},
		{"capped", "86400", httpclient.RetryAfterCap},
		{"absent", "", 0},
		{"malformed", "soon", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, nil)
			c := newClient(t, f.srv.URL, transport.Config{})
			d := detect(t, c, f, v4)
			f.set(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Application-Version", v4)
				if tc.value != "" {
					w.Header().Set("Retry-After", tc.value)
				}
				w.WriteHeader(http.StatusTooManyRequests)
			})
			var out any
			res := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
			se, ok := errors.AsType[*arrapi.StatusError](res.Err)
			if !ok || se.Code != 429 {
				t.Fatalf("Err = %v, want *StatusError 429", res.Err)
			}
			if got := se.RetryAfterHint(); got != tc.want {
				t.Errorf("RetryAfterHint() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStatusErrorRedactsTheKeyOverTheWire(t *testing.T) {
	f := newFake(t, nil)
	c := newClient(t, f.srv.URL, transport.Config{})
	d := detect(t, c, f, v4)
	f.set(reply(401, v4, `{"message":"key `+testKeyText+` is not recognized"}`))
	var out any
	res := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
	se, ok := errors.AsType[*arrapi.StatusError](res.Err)
	if !ok {
		t.Fatalf("Err = %v, want *StatusError", res.Err)
	}
	for what, s := range map[string]string{"Body": se.Body, "Message": se.Message, "Error()": se.Error()} {
		assertNoNeedle(t, what, s, testKeyText)
	}
	if se.Message != "key [redacted] is not recognized" {
		t.Errorf("Message = %q", se.Message)
	}
}

// A transport failure httpclient does not judge transient ends the read under a live
// context; a refused connection is retried.
func TestTransportFailureRetriedOnlyWhenTransient(t *testing.T) {
	for name, tc := range map[string]struct {
		cause error
		next  transport.Next
	}{
		"an unclassified failure": {errors.New("took the request, then failed"), transport.NextDone},
		"a refused connection":    {&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, transport.NextRetry},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, nil)
			next := &http.Transport{}
			t.Cleanup(next.CloseIdleConnections)
			fails := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v3/series" {
					return nil, tc.cause
				}
				return next.RoundTrip(req)
			})
			c := newClient(t, f.srv.URL, transport.Config{HTTPClient: &http.Client{Transport: fails}})
			d := detect(t, c, f, v4)
			var out any
			res := c.GetJSON(t.Context(), d, "/api/v3/series", transport.MaxListBytes, &out)
			if res.Err == nil || res.Verdict != transport.VerdictTransport || res.Next != tc.next {
				t.Errorf("GetJSON = (%v, %v, %v), want a transport failure with next %v", res.Err, res.Verdict, res.Next, tc.next)
			}
		})
	}
}
