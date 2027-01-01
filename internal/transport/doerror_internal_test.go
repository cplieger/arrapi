package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
)

func TestSafeDoError(t *testing.T) {
	const key = "test-key-7f3a"
	c := internalClient(t, key)
	cause := errors.New("connection reset")
	t.Run("a chain without the key is kept", func(t *testing.T) {
		err := c.safeDoError("/api/v3/series", &url.Error{Op: "Get", URL: "http://sonarr:8989/api/v3/series?apikey=" + key, Err: cause})
		if want := "arrapi: request /api/v3/series: "; !strings.HasPrefix(err.Error(), want) {
			t.Errorf("Error() = %q, want it to start %q", err.Error(), want)
		}
		if !errors.Is(err, cause) {
			t.Error("the cause is no longer reachable")
		}
		if _, ok := errors.AsType[*url.Error](err); ok {
			t.Error("the *url.Error survived")
		}
	})
	t.Run("a key in a *url.Error's cause renders nowhere", func(t *testing.T) {
		withKey := fmt.Errorf("dial tcp: lookup %s.example: no such host", key)
		err := c.safeDoError("/api/v3/series", &url.Error{Op: "Get", URL: "http://x", Err: withKey})
		if e := treeNodeRendering(err, key); e != nil {
			t.Errorf("tree error %T renders the key", e)
		}
	})
	t.Run("a key hidden below a wrapper that does not render it", func(t *testing.T) {
		err := c.safeDoError("/api/v3/series", quiet{inner: errors.New("host " + key)})
		if e := treeNodeRendering(err, key); e != nil {
			t.Errorf("tree error %T renders the key", e)
		}
		if want := "arrapi: request /api/v3/series: The request failed, and the cause is not known."; err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
	})
	t.Run("a key in one branch below a *url.Error renders nowhere", func(t *testing.T) {
		tree := branched{errs: []error{cause, errors.New("X-Api-Key: " + key)}}
		err := c.safeDoError("/api/v3/series", &url.Error{Op: "Get", URL: "http://x", Err: tree})
		if e := treeNodeRendering(err, key); e != nil {
			t.Errorf("tree error %T renders the key", e)
		}
	})
	t.Run("a key only %+v renders", func(t *testing.T) {
		err := c.safeDoError("/api/v3/series", verbose{detail: "X-Api-Key: " + key})
		if e := treeNodeRendering(err, key); e != nil {
			t.Errorf("tree error %T renders the key", e)
		}
	})
	t.Run("an error tree without the key is kept", func(t *testing.T) {
		tree := branched{errs: []error{cause, errors.New("dial refused")}}
		if err := c.safeDoError("/api/v3/series", tree); !errors.Is(err, cause) {
			t.Errorf("Err = %v, want the tree's branches reachable", err)
		}
	})
}

// TestRedactionKeepsRedirectRefusal: a key that is a word of the refusal's own wording
// makes the error render it, and the refusal still reaches errors.As with its Reason
// and Followed, its Path, Origin and URL holding no key.
func TestRedactionKeepsRedirectRefusal(t *testing.T) {
	tests := []struct {
		key     string
		refusal redirectRefusedError
		reason  arrapi.RedirectReason
	}{
		{"refused", redirectRefusedError{target: &url.URL{Scheme: "http", Host: "refused.example"}}, arrapi.RedirectOtherOrigin},
		{"redirect", redirectRefusedError{target: &url.URL{Scheme: "http", Host: "other.example"}, followed: 2}, arrapi.RedirectOtherOrigin},
		{"change", redirectRefusedError{target: &url.URL{Scheme: "https", Host: "change.example"}, upgrade: true}, arrapi.RedirectHTTPSUpgrade},
		{"stopped", redirectRefusedError{target: &url.URL{Scheme: "http", Host: "stopped.example"}, followed: 5, tooMany: true}, arrapi.RedirectTooMany},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			c := internalClient(t, tc.key)
			tc.refusal.cause = errors.New("refused by the policy")
			err := c.safeDoError("/api/v3/"+tc.key, &tc.refusal)
			if strings.Contains(err.Error(), tc.key) {
				t.Errorf("Error() = %q renders the key", err.Error())
			}
			refused, ok := errors.AsType[*arrapi.RedirectRefusedError](err)
			if !ok {
				t.Fatalf("Err = %v, want a *arrapi.RedirectRefusedError reachable through errors.As", err)
			}
			if refused.Reason != tc.reason || refused.Followed != tc.refusal.followed {
				t.Errorf("Reason, Followed = %v, %d, want %v, %d", refused.Reason, refused.Followed, tc.reason, tc.refusal.followed)
			}
			for name, v := range map[string]string{"Path": refused.Path, "Origin": refused.Origin, "URL": refused.URL} {
				if strings.Contains(v, tc.key) {
					t.Errorf("%s = %q holds the key", name, v)
				}
			}
			if refused.Origin == "" || (tc.reason == arrapi.RedirectHTTPSUpgrade) != (refused.URL != "") {
				t.Errorf("Origin, URL = %q, %q, want the origin and a URL only for an upgrade", refused.Origin, refused.URL)
			}
		})
	}
}

// TestRedactionKeepsCauses: a key that is a word of a cause's fixed text, or of the
// class httpclient renders a cause as, keeps errors.Is and the transient verdict
// answering as they do without the key, and errors.As reaches no value that renders it.
func TestRedactionKeepsCauses(t *testing.T) {
	refused := &net.OpError{
		Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 8989},
		Err: os.NewSyscallError("connect", syscall.ECONNREFUSED),
	}
	tests := []struct {
		key       string
		cause     error
		is        error
		transient bool
	}{
		{"refused", refused, syscall.ECONNREFUSED, true},
		{"transport", &url.Error{Op: "Get", URL: "http://x", Err: refused}, syscall.ECONNREFUSED, true},
		{"failure", &url.Error{Op: "Get", URL: "http://x", Err: fmt.Errorf("read: %w", syscall.ECONNRESET)}, syscall.ECONNRESET, true},
		{"reset", fmt.Errorf("read: %w", syscall.ECONNRESET), syscall.ECONNRESET, true},
		{"unexpected", fmt.Errorf("read body: %w", io.ErrUnexpectedEOF), io.ErrUnexpectedEOF, true},
		{"deadline", fmt.Errorf("dial: %w", context.DeadlineExceeded), context.DeadlineExceeded, false},
		{"transport", &url.Error{Op: "Get", URL: "http://x", Err: foreign{inner: context.DeadlineExceeded}}, context.DeadlineExceeded, false},
		{"tcp4", &net.OpError{Op: "proxyconnect", Net: "tcp", Err: &net.OpError{Op: "dial", Net: "tcp4", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}, syscall.ECONNREFUSED, true},
		{"tcp6", &net.OpError{Op: "dial", Net: "tcp", Err: &net.OpError{Op: "dial", Net: "tcp6", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}, syscall.ECONNREFUSED, true},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			c := internalClient(t, tc.key)
			err := c.safeDoError("/api/v3/series", tc.cause)
			if e := treeNodeRendering(err, tc.key); e != nil {
				t.Errorf("tree error %T renders the key", e)
			}
			if !errors.Is(err, tc.is) {
				t.Errorf("Err = %v, want %v reachable through errors.Is", err, tc.is)
			}
			if got := httpclient.IsTransient(err); got != tc.transient {
				t.Errorf("IsTransient = %v, want %v", got, tc.transient)
			}
			for e := err; e != nil; {
				op, ok := errors.AsType[*net.OpError](e)
				if !ok {
					break
				}
				if strings.Contains(op.Error(), tc.key) {
					t.Errorf("errors.As reached %q, which renders the key", op.Error())
				}
				e = op.Err
			}
		})
	}
	t.Run("a cause rendering no key stays reachable as httpclient's copy", func(t *testing.T) {
		c := internalClient(t, "body")
		err := c.safeDoError("/api/v3/series", fmt.Errorf("read body: %w", refused))
		op, ok := errors.AsType[*net.OpError](err)
		if !ok || op.Op != "dial" || op.Net != "tcp" || !errors.Is(op, syscall.ECONNREFUSED) {
			t.Fatalf("errors.As(*net.OpError) = %v, %v, want a copy of the dial error with its Op, Net and errno", op, ok)
		}
		if op.Addr != nil {
			t.Errorf("Addr = %v, want none in the copy", op.Addr)
		}
	})
	for _, tc := range []struct {
		key   string
		cause error
	}{
		{"lookup", &net.DNSError{Err: "no such host", Name: "sonarr.invalid", IsNotFound: true}},
		{"sendmsg", fmt.Errorf("write: %w", os.NewSyscallError("sendmsg", syscall.ECONNRESET))},
	} {
		t.Run("a key that is a word of a copy errors.As reaches: "+tc.key, func(t *testing.T) {
			c := internalClient(t, tc.key)
			err := c.safeDoError("/api/v3/series", tc.cause)
			if e := treeNodeRendering(err, tc.key); e != nil {
				t.Errorf("tree error %T renders the key", e)
			}
			if dns, ok := errors.AsType[*net.DNSError](err); ok && strings.Contains(dns.Error(), tc.key) {
				t.Errorf("errors.As reached %q, which renders the key", dns.Error())
			}
			if sys, ok := errors.AsType[*os.SyscallError](err); ok && strings.Contains(sys.Error(), tc.key) {
				t.Errorf("errors.As reached %q, which renders the key", sys.Error())
			}
		})
	}
}

// An error whose text holds the key keeps its errors.Is, and errors.As hands it out to nobody.
func TestAnErrorThatRendersTheKeyIsNotHandedOut(t *testing.T) {
	const key = "sentinel-key"
	cause := spelled("refused for " + key)
	err := internalClient(t, key).leaving(fmt.Errorf("arrapi: request /x: %w", cause))
	if got, ok := errors.AsType[spelled](err); ok || got != "" {
		t.Errorf("errors.As reached %q", got)
	}
	if !errors.Is(err, cause) {
		t.Error("errors.Is no longer finds the cause")
	}
	if e := treeNodeRendering(err, key); e != nil {
		t.Errorf("tree error %T renders the key", e)
	}
}

type spelled string

func (s spelled) Error() string { return string(s) }

func TestTheKeyInTheLongFormOfAnErrorIsFound(t *testing.T) {
	const key = "sentinel-key"
	err := internalClient(t, key).leaving(fmt.Errorf("arrapi: request /x: %w", verbose{detail: key}))
	if e := treeNodeRendering(err, key); e != nil {
		t.Errorf("tree error %T renders the key", e)
	}
}

// TestKeyWalkVisitsEachErrorOnce: each of a chain's operations reads the text below it
// three times at most, for Error, for %+v and for the copy errors.As gives.
func TestKeyWalkVisitsEachErrorOnce(t *testing.T) {
	const operations = 16
	reads := 0
	var err error = counted{&reads}
	for range operations {
		err = &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	if internalClient(t, "test-key-7f3a").treeRendersKey(err) {
		t.Error("the walk found a key in a chain that holds none")
	}
	if most := 3 * (operations + 1); reads > most {
		t.Errorf("the innermost text was read %d times, want at most %d", reads, most)
	}
}

// counted counts the readings of its text.
type counted struct{ reads *int }

func (e counted) Error() string { *e.reads++; return "connection refused" }

// TestFailedRequestIsNoAnswer: a request without an answer is KindNoAnswer, also when
// its error is a copy without the key.
func TestFailedRequestIsNoAnswer(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	for _, key := range []string{"test-key-7f3a", "refused"} {
		err := internalClient(t, key).safeDoError("/api/v3/series", refused)
		if got := arrapi.KindOf(err); got != arrapi.KindNoAnswer {
			t.Errorf("with the key %q, KindOf(%v) = %v, want %v", key, err, got, arrapi.KindNoAnswer)
		}
	}
}

// quiet renders a fixed text over an inner error that holds more.
type quiet struct{ inner error }

func (quiet) Error() string   { return "request failed" }
func (q quiet) Unwrap() error { return q.inner }

// foreign renders its inner error's text behind a type httpclient classifies as a
// failure of unknown cause, whose cause only its Is and As reach.
type foreign struct{ inner error }

func (f foreign) Error() string { return "op: " + f.inner.Error() }
func (f foreign) Unwrap() error { return f.inner }

// branched renders a fixed text over several errors that hold more.
type branched struct{ errs []error }

func (branched) Error() string     { return "request failed" }
func (b branched) Unwrap() []error { return b.errs }

// treeNodeRendering returns the first error of err's tree, through both Unwrap
// forms, whose Error() or %+v holds s; nil when none does.
func treeNodeRendering(err error, s string) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), s) || strings.Contains(fmt.Sprintf("%+v", err), s) {
		return err
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return treeNodeRendering(u.Unwrap(), s)
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if found := treeNodeRendering(e, s); found != nil {
				return found
			}
		}
	}
	return nil
}

// verbose renders its detail only under %+v, as a stack-carrying error does.
type verbose struct{ detail string }

func (verbose) Error() string { return "request failed" }

func (v verbose) Format(f fmt.State, verb rune) {
	if verb == 'v' && f.Flag('+') {
		_, _ = io.WriteString(f, "request failed: "+v.detail)
		return
	}
	_, _ = io.WriteString(f, "request failed")
}
