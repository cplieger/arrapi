package detect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"syscall"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/masked"
)

// newRefusal returns the error transport.New gives for baseURL and key.
func newRefusal(t *testing.T, baseURL string, key masked.Secret) error {
	t.Helper()
	c, err := transport.New(baseURL, key, transport.Config{})
	if err == nil {
		c.Close()
		t.Fatalf("transport.New(%q) accepted it", baseURL)
	}
	return err
}

// TestDamaged pins which status answer reads as damaged: a *DecodeError of an answer
// that claims to be JSON, by its media type folded in ASCII, and whose JSON does not parse.
func TestDamaged(t *testing.T) {
	decode := func(ct string, cause error) error {
		return &arrapi.DecodeError{ContentType: ct, Err: cause, Status: 200}
	}
	syntax := &json.SyntaxError{Offset: 15}
	shape := &json.UnmarshalTypeError{Value: "array", Type: reflect.TypeFor[StatusDoc]()}
	tests := []struct {
		err  error
		name string
		want bool
	}{
		{decode("application/json", syntax), "cut JSON", true},
		{decode("Application/JSON", syntax), "cut JSON, upper case", true},
		{decode("application/problem+json", syntax), "cut problem JSON", true},
		{decode("application/PROBLEM+JSON", syntax), "cut problem JSON, upper case", true},
		{fmt.Errorf("wrapped: %w", decode("application/json", syntax)), "cut JSON, wrapped", true},
		{decode("text/html", syntax), "cut HTML", false},
		{decode("", syntax), "cut, no content type", false},
		{decode("application/jsonp", syntax), "cut, a JSON-like type", false},
		{decode("application/json+xml", syntax), "cut, json not the suffix", false},
		{decode("+json", syntax), "cut, a bare suffix", false},
		{decode("application/+json", syntax), "cut, a suffix without a subtype name", false},
		{decode("/problem+json", syntax), "cut, a subtype without a type", false},
		{decode("application/json", shape), "JSON of another shape", false},
		{decode("application/json", nil), "a decode error without a cause", false},
		{&arrapi.ResponseTooLargeError{Limit: 1 << 20}, "over the cap", false},
		{nil, "no error", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := damaged(tc.err); got != tc.want {
				t.Errorf("damaged(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestClassify pins the reason of every error detection or New can return, first
// matching row first: a *ServerChangedError before the *StatusError it wraps, a 400
// before any other status.
func TestClassify(t *testing.T) {
	notAPI := func(ct string, cause error) error {
		return &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Err: &arrapi.DecodeError{ContentType: ct, Err: cause, Status: 200}}
	}
	damagedAnswer := func(ct string) error {
		return &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonDamagedAnswer, Err: &arrapi.DecodeError{ContentType: ct, Err: &json.SyntaxError{}, Status: 200}}
	}
	syntax := &json.SyntaxError{Offset: 15}
	shape := &json.UnmarshalTypeError{Value: "array", Type: reflect.TypeFor[StatusDoc]()}
	status := func(code int) error { return &arrapi.StatusError{Code: code} }
	unsupported := func(r arrapi.UnsupportedReason) error { return &arrapi.UnsupportedAPIError{Reason: r} }
	tests := []struct {
		err  error
		name string
		want arrapi.CheckReason
	}{
		{newRefusal(t, "http://arr.test", masked.NewSecret("")), "empty key", arrapi.CheckKey},
		{newRefusal(t, "http://arr.test", masked.NewSecret("a+b")), "key outside the alphabet", arrapi.CheckKey},
		{newRefusal(t, "ftp://x", testKey), "not http", arrapi.CheckURL},
		{newRefusal(t, "http://x/?q", testKey), "a query", arrapi.CheckURL},
		{newRefusal(t, "http:///p", testKey), "no host", arrapi.CheckURL},
		{unsupported(arrapi.ReasonWrongApp), "another application", arrapi.CheckWrongApp},
		{damagedAnswer("application/json"), "a damaged answer", arrapi.CheckServer},
		{fmt.Errorf("wrapped: %w", damagedAnswer("application/json")), "a damaged answer, wrapped", arrapi.CheckServer},
		{unsupported(arrapi.ReasonDamagedAnswer), "a damaged answer without a cause", arrapi.CheckServer},
		{notAPI("application/json", syntax), "not the API over cut JSON", arrapi.CheckNotArrAPI},
		{notAPI("application/json", shape), "JSON of another shape", arrapi.CheckNotArrAPI},
		{&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI}, "a status without appName", arrapi.CheckNotArrAPI},
		{&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Err: &arrapi.ResponseTooLargeError{Limit: 1 << 20}}, "over the cap", arrapi.CheckNotArrAPI},
		{unsupported(arrapi.ReasonV5Unreachable), "v5 unreachable", arrapi.CheckUnsupported},
		{unsupported(arrapi.ReasonUnsupportedVersion), "unsupported version", arrapi.CheckUnsupported},
		{unsupported(arrapi.ReasonUnknownGeneration), "unknown generation", arrapi.CheckUnsupported},
		{unsupported(arrapi.ReasonNoVersionHeader), "no version header", arrapi.CheckUnsupported},
		{&arrapi.ServerChangedError{Status: &arrapi.StatusError{Code: 401}}, "server changed over a 401", arrapi.CheckServer},
		{&arrapi.ServerChangedError{Status: &arrapi.StatusError{Code: 404}}, "server changed over a 404", arrapi.CheckServer},
		{&arrapi.ServerChangedError{}, "server changed over a success", arrapi.CheckServer},
		{status(401), "401", arrapi.CheckKey},
		{status(403), "403", arrapi.CheckKey},
		{status(404), "404", arrapi.CheckBasePath},
		{fmt.Errorf("wrapped: %w", status(404)), "404, wrapped", arrapi.CheckBasePath},
		{status(400), "400", arrapi.CheckURL},
		{status(408), "408", arrapi.CheckServer},
		{status(429), "429", arrapi.CheckServer},
		{status(500), "500", arrapi.CheckServer},
		{status(501), "501", arrapi.CheckServer},
		{status(502), "502", arrapi.CheckServer},
		{status(302), "302", arrapi.CheckServer},
		{status(410), "410", arrapi.CheckServer},
		{&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, "refused dial", arrapi.CheckURL},
		{&net.DNSError{Err: "no such host", Name: "arr.invalid", IsNotFound: true}, "unknown host", arrapi.CheckURL},
		{context.DeadlineExceeded, "the 5 s bound", arrapi.CheckURL},
		{errors.New("arrapi: request /api: connection reset"), "any other error", arrapi.CheckURL},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(tc.err); got != tc.want {
				t.Errorf("classify(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}

func TestCheckFailure(t *testing.T) {
	cause := &arrapi.StatusError{Code: 401}
	t.Run("a live context", func(t *testing.T) {
		err := CheckFailure(t.Context(), cause)
		ce, ok := errors.AsType[*arrapi.CheckError](err)
		if !ok || ce.Reason != arrapi.CheckKey || ce.Err != cause {
			t.Fatalf("CheckFailure = %#v, want a CheckKey *CheckError wrapping the cause", err)
		}
	})
	t.Run("an ended context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := CheckFailure(ctx, cause)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("CheckFailure = %v, want context.Canceled", err)
		}
		if _, ok := errors.AsType[*arrapi.CheckError](err); ok {
			t.Errorf("CheckFailure = %v, want no *CheckError", err)
		}
	})
}
