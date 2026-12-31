package arrapi_test

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/httpclient/v2"
)

// hostile is server text that would forge a log line (CR, LF), reorder it (a bidi
// override) or flood it (1 MiB), if Error rendered it as given.
var hostile = "a\r\nforged\u202eb" + strings.Repeat("x", 1<<20)

// assertOneLine fails unless s carries no rune a single-line sink must not receive.
func assertOneLine(t *testing.T, s string) {
	t.Helper()
	for i, r := range s {
		if textsafe.IsUnsafeSingleLine(r) {
			t.Fatalf("Error() holds unsafe rune %U at byte %d", r, i)
		}
	}
}

func TestStatusErrorError(t *testing.T) {
	tests := []struct {
		name string
		err  *arrapi.StatusError
		want string
	}{
		{
			"a message renders nowhere",
			&arrapi.StatusError{Code: 400, Path: "/api/v5/episode", Message: "seriesId is required", Body: `{"message":"seriesId is required","description":"at Sonarr.Api"}`},
			"arrapi: /api/v5/episode: HTTP 400",
		},
		{
			"a body renders nowhere",
			&arrapi.StatusError{Code: 502, Path: "/api/v3/series", Body: "<html>Bad Gateway</html>"},
			"arrapi: /api/v3/series: HTTP 502",
		},
		{
			"a multi-line body renders nowhere",
			&arrapi.StatusError{Code: 502, Path: "/api/v3/series", Body: "upstream failed\r\nlevel=INFO msg=forged"},
			"arrapi: /api/v3/series: HTTP 502",
		},
		{
			"bare without message or body",
			&arrapi.StatusError{Code: 500, Path: "/api/v3/movie"},
			"arrapi: /api/v3/movie: HTTP 500",
		},
		{
			"attributed adds no text",
			&arrapi.StatusError{Code: 500, Path: "/api/v3/movie", Attributed: true},
			"arrapi: /api/v3/movie: HTTP 500",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatusErrorErrorIsOneLine(t *testing.T) {
	for name, e := range map[string]*arrapi.StatusError{
		"message": {Code: 500, Path: hostile, Message: hostile},
		"body":    {Code: 500, Path: hostile, Body: hostile},
		"bare":    {Code: 500, Path: hostile},
	} {
		t.Run(name, func(t *testing.T) { assertOneLine(t, e.Error()) })
	}
}

// TestStatusErrorIsTransient pins httpclient's default retry policy in a table of its
// own, so a drift in the dependency fails here and not only in httpclient.
func TestStatusErrorIsTransient(t *testing.T) {
	for code, want := range map[int]bool{
		400: false, 404: false, 408: true, 429: false, 499: false,
		500: true, 501: false, 502: true, 503: true, 504: true, 505: false, 506: false,
		507: true, 508: false, 510: false, 511: false, 599: true, 600: false,
	} {
		t.Run(fmt.Sprintf("HTTP %d", code), func(t *testing.T) {
			if got := (&arrapi.StatusError{Code: code}).IsTransient(); got != want {
				t.Errorf("IsTransient() = %v, want %v", got, want)
			}
		})
	}
}

func TestStatusErrorIsTransientMatchesHTTPClient(t *testing.T) {
	for code := 100; code <= 999; code++ {
		want := httpclient.NewStatusError(code, 0).IsTransient()
		t.Run(fmt.Sprintf("HTTP %d", code), func(t *testing.T) {
			e := &arrapi.StatusError{Code: code}
			if got := e.IsTransient(); got != want {
				t.Errorf("IsTransient() = %v, want %v", got, want)
			}
			if got := httpclient.IsTransient(fmt.Errorf("wrapped: %w", e)); got != want {
				t.Errorf("httpclient.IsTransient(wrapped) = %v, want %v", got, want)
			}
		})
	}
}

// TestStatusErrorIsMatchesHTTPClient: for every code and class sentinel, arrapi's
// verdict is httpclient's own, bare and through each wrapper that reaches it.
func TestStatusErrorIsMatchesHTTPClient(t *testing.T) {
	sentinels := []error{httpclient.ErrUnauthorized, httpclient.ErrForbidden, httpclient.ErrRateLimited, httpclient.ErrServerError}
	for code := 100; code <= 999; code++ {
		t.Run(fmt.Sprintf("HTTP %d", code), func(t *testing.T) {
			se := &arrapi.StatusError{Code: code, Path: "/api/v3/release"}
			wrapped := map[string]error{
				"bare":          se,
				"fmt wrap":      fmt.Errorf("wrapped: %w", se),
				"GrabError":     &arrapi.GrabError{Err: se, Reason: arrapi.GrabUnavailable},
				"ServerChanged": &arrapi.ServerChangedError{Status: se},
			}
			for _, target := range sentinels {
				want := errors.Is(httpclient.NewStatusError(code, 0), target)
				for name, err := range wrapped {
					if got := errors.Is(err, target); got != want {
						t.Errorf("%s: errors.Is(%v) = %v, want %v", name, target, got, want)
					}
				}
			}
		})
	}
	if errors.Is(&arrapi.StatusError{Code: 401}, errors.New("unauthorized")) {
		t.Error("errors.Is matched a sentinel that is not httpclient's")
	}
}

func TestStatusErrorRetryAfterHintWithoutHint(t *testing.T) {
	var hint httpclient.RetryAfterHint = &arrapi.StatusError{Code: 503, Path: "/api/v3/series"}
	if got := hint.RetryAfterHint(); got != 0 {
		t.Errorf("RetryAfterHint() without a hint = %v, want 0", got)
	}
}

func TestResponseTooLargeErrorError(t *testing.T) {
	e := &arrapi.ResponseTooLargeError{Path: "/api/v3/series", Limit: 64 << 20}
	want := "arrapi: /api/v3/series: response exceeds 67108864-byte limit"
	if got := e.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// TestUnsupportedAPIErrorNamesTheFix: the text names the fix for every reason, renders
// an application name only when it equals a constant arrapi declares, and chooses a
// ReasonV5Unreachable claim from Path alone, so nothing the server sent reaches it.
func TestUnsupportedAPIErrorNamesTheFix(t *testing.T) {
	tests := []struct {
		name   string
		err    *arrapi.UnsupportedAPIError
		want   []string
		absent []string
	}{
		{
			"Sonarr v5 (API v5) reachable only over the fallback v3",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonV5Unreachable, App: "Sonarr", Version: "5.0.0.2635", Want: "Sonarr", Path: "/api/v3/system/status"},
			[]string{"/api/v5/system/status answers 404 while /api/v3 answers as Sonarr 5 or later", "arrapi reads Sonarr 5 and later only over /api/v5", "let /api/v5 through the reverse proxy"},
			[]string{"5.0.0.2635"},
		},
		{
			"Sonarr v5 (API v5) announced, its v5 status answers 404",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonV5Unreachable, Current: "v5", Deprecated: []string{"v3"}, Want: "Sonarr", Path: "/api/v5/system/status"},
			[]string{"the server announces API v5 but /api/v5/system/status answers 404", "let /api/v5 through the reverse proxy"},
			[]string{"v3"},
		},
		{
			"Sonarr v5 (API v5) announced under a key that redacts Current",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonV5Unreachable, Current: "[redacted]", Want: "Sonarr", Path: "/api/v5/system/status"},
			[]string{"the server announces API v5 but /api/v5/system/status answers 404", "let /api/v5 through the reverse proxy"},
			[]string{"[redacted]", "/api/v3"},
		},
		{
			"Sonarr v3 (unsupported)",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonUnsupportedVersion, App: "Sonarr", Version: "3.0.10.1567", Want: "Sonarr", Path: "/api/v3/system/status"},
			[]string{"this Sonarr version is not supported", "arrapi reads Sonarr 4 over /api/v3 and Sonarr 5 and later over /api/v5"},
			[]string{"3.0.10.1567"},
		},
		{
			"unknown generation with deprecated list",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonUnknownGeneration, App: "Sonarr", Version: "7.0.0.1", Current: "v7", Deprecated: []string{"v6", "v4"}, Want: "Sonarr"},
			[]string{"Sonarr announces an API generation arrapi does not implement"},
			[]string{"v7", "v6", "7.0.0.1", "deprecated"},
		},
		{
			"unknown generation without deprecated list",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonUnknownGeneration, App: "Radarr", Version: "7.0.0.1", Current: "v4", Want: "Radarr"},
			[]string{"Radarr announces an API generation arrapi does not implement"},
			[]string{"v4", "7.0.0.1"},
		},
		{
			"wrong application arrapi declares",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonWrongApp, App: "Radarr", Version: "6.4.4.10685", Want: "Sonarr", Path: "/api/v3/system/status"},
			[]string{"the URL answers as Radarr, not Sonarr"},
			[]string{"6.4.4.10685"},
		},
		{
			"wrong application arrapi does not declare",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonWrongApp, App: "Prowlarr", Version: "1.2.3.4", Want: "Sonarr", Path: "/api/v3/system/status"},
			[]string{"the URL does not answer as Sonarr"},
			[]string{"Prowlarr", "1.2.3.4"},
		},
		{
			"not the API",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Want: "Sonarr", Path: "/api/v5/system/status"},
			[]string{"/api/v5/system/status answered with a web page or other content, not the Sonarr API", "check the URL's base path"},
			nil,
		},
		{
			"a damaged answer",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonDamagedAnswer, Want: "Sonarr", Path: "/api/v3/system/status", Err: &arrapi.DecodeError{Path: "/api/v3/system/status", ContentType: "application/json"}},
			[]string{"/api/v3/system/status answered with JSON that is cut or malformed, not a whole Sonarr status", "the server or a proxy in front of it failed"},
			[]string{"base path", "decode"},
		},
		{
			"no version header",
			&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNoVersionHeader, App: "Radarr", Version: "6.4.4.10685", Want: "Radarr", Path: "/api/v3/system/status"},
			[]string{"Radarr's answer to /api/v3/system/status carries no X-Application-Version", "let the header through the reverse proxy"},
			[]string{"6.4.4.10685"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.err.Error()
			if !strings.HasPrefix(got, "arrapi: ") {
				t.Errorf("Error() = %q, want the arrapi: prefix", got)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("Error() = %q, want it to contain %q", got, w)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(got, a) {
					t.Errorf("Error() = %q, want it to hold no %q", got, a)
				}
			}
		})
	}
}

func TestUnsupportedAPIErrorRendersOneBoundedLine(t *testing.T) {
	reasons := []arrapi.UnsupportedReason{
		0,
		arrapi.ReasonV5Unreachable,
		arrapi.ReasonUnsupportedVersion,
		arrapi.ReasonUnknownGeneration,
		arrapi.ReasonWrongApp,
		arrapi.ReasonNotAPI,
		arrapi.ReasonNoVersionHeader,
		arrapi.ReasonDamagedAnswer,
	}
	for _, reason := range reasons {
		t.Run(fmt.Sprintf("server fields, reason %d", reason), func(t *testing.T) {
			e := &arrapi.UnsupportedAPIError{
				Reason:     reason,
				App:        hostile,
				Version:    hostile,
				Current:    hostile,
				Deprecated: slices.Repeat([]string{hostile}, 20),
				Want:       "Sonarr",
				Path:       "/api/v3/system/status",
			}
			got := e.Error()
			assertOneLine(t, got)
			if strings.Contains(got, strings.Repeat("x", 65)) {
				t.Errorf("Error() renders a server field over 64 bytes")
			}
			if len(got) > 1024 {
				t.Errorf("len(Error()) = %d, want at most 1024 with every server field capped", len(got))
			}
		})
		t.Run(fmt.Sprintf("every field, reason %d", reason), func(t *testing.T) {
			e := &arrapi.UnsupportedAPIError{
				Reason: reason, App: hostile, Version: hostile, Current: hostile,
				Deprecated: []string{hostile}, Want: hostile, Path: hostile,
			}
			assertOneLine(t, e.Error())
		})
	}
}

func TestServerChangedErrorFields(t *testing.T) {
	var names []string
	for f := range reflect.TypeFor[arrapi.ServerChangedError]().Fields() {
		names = append(names, f.Name)
	}
	want := []string{"Status", "Origin", "Path", "From", "To"}
	if !slices.Equal(names, want) {
		t.Errorf("ServerChangedError fields = %v, want exactly %v", names, want)
	}
}

func TestServerChangedErrorError(t *testing.T) {
	const (
		origin  = "http://sonarr.example:8989"
		keyPath = "/api/v3/series/0123456789abcdef0123456789abcdef?apikey=0123456789abcdef" // gitleaks:allow: a key-shaped placeholder Error must never render
	)
	changed := "arrapi: http://sonarr.example:8989 answered with another version than this client relied on: the server behind the URL changed"
	unconfirmed := "arrapi: http://sonarr.example:8989: its version is no longer confirmed, so a later call checks it again"
	tests := []struct {
		name string
		err  *arrapi.ServerChangedError
		want string
	}{
		{"another version answered", &arrapi.ServerChangedError{Origin: origin, Path: keyPath, From: "4.0.20.3014", To: "5.0.0.2635"}, changed},
		{"no version answered", &arrapi.ServerChangedError{Origin: origin, Path: keyPath, From: "4.0.20.3014"}, unconfirmed},
		{"two versions the key presents alike", &arrapi.ServerChangedError{Origin: origin, Path: keyPath, From: "4.[redacted].0.1", To: "4.[redacted].0.1"}, changed},
		{
			"with the answer that failed",
			&arrapi.ServerChangedError{Status: &arrapi.StatusError{Code: 503, Path: keyPath}, Origin: origin, Path: keyPath, From: "4.0.20.3014", To: "5.0.0.2635"},
			changed,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.err.Error()
			if got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
			for _, rendered := range []string{got, fmt.Sprintf("%v", tc.err), fmt.Sprintf("%+v", tc.err)} {
				for _, banned := range []string{"/api", "?", "0123456789abcdef", "Sonarr", "Radarr", "sent to", "4.", "5.0", "  "} {
					if strings.Contains(rendered, banned) {
						t.Errorf("rendering %q contains %q", rendered, banned)
					}
				}
			}
		})
	}
}

func TestServerChangedErrorRendersOneBoundedLine(t *testing.T) {
	hostileOrigin := "http://a\r\nforged\u202e" + strings.Repeat("o", 1<<20)
	tests := []struct {
		name string
		to   string
	}{
		{"changed", hostile},
		{"unconfirmed", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := &arrapi.ServerChangedError{Origin: hostileOrigin, From: hostile, To: tc.to}
			got := e.Error()
			assertOneLine(t, got)
			if strings.Contains(got, "x") {
				t.Errorf("Error() = %.80q renders a version", got)
			}
			if strings.Contains(got, strings.Repeat("o", 256)) {
				t.Errorf("Error() renders an origin over 255 bytes")
			}
		})
	}
}

func TestRedirectRefusedErrorRendersOneBoundedLine(t *testing.T) {
	const origin, url = "http://portal.example", "http://portal.example/sonarr"
	tests := []struct {
		name   string
		reason arrapi.RedirectReason
		holds  string
	}{
		{"the zero reason", 0, "redirect to another address refused"},
		{"another origin", arrapi.RedirectOtherOrigin, "redirect to another address refused"},
		{"an https upgrade", arrapi.RedirectHTTPSUpgrade, "change the url to https"},
		{"the hop cap", arrapi.RedirectTooMany, "stopped after 5 redirects"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := &arrapi.RedirectRefusedError{Path: hostile, Origin: origin, URL: url, Followed: 5, Reason: tc.reason}
			got := e.Error()
			assertOneLine(t, got)
			if !strings.Contains(got, tc.holds) {
				t.Errorf("Error() = %.80q, want it to name %q", got, tc.holds)
			}
			if strings.Contains(got, "portal") {
				t.Errorf("Error() = %.80q names the address the server chose", got)
			}
		})
	}
}

func TestServerChangedErrorUnwrap(t *testing.T) {
	bare := &arrapi.ServerChangedError{Origin: "http://sonarr:8989", From: "4.0.20.3014", To: "5.0.0.2635"}
	if got := bare.Unwrap(); got != nil {
		t.Errorf("Unwrap() without Status = %#v, want a nil error", got)
	}
	if _, ok := errors.AsType[*arrapi.StatusError](bare); ok {
		t.Error("errors.As found a *StatusError on a ServerChangedError without Status")
	}

	status := &arrapi.StatusError{Code: 404, Path: "/api/v3/series/1"}
	withStatus := &arrapi.ServerChangedError{Status: status, Origin: "http://sonarr:8989", From: "4.0.20.3014", To: "5.0.0.2635"}
	got, ok := errors.AsType[*arrapi.StatusError](fmt.Errorf("call: %w", withStatus))
	if !ok || got != status {
		t.Errorf("errors.As = %v, %v; want the Status pointer", got, ok)
	}
}

func TestErrCommandOutcomeUnknownWrapsItsCause(t *testing.T) {
	changed := &arrapi.ServerChangedError{Origin: "http://sonarr:8989", From: "4.0.20.3014", To: "5.0.0.2635"}
	noHeader := &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNoVersionHeader, Want: "Sonarr", Path: "/api/v3/command"}

	err := fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, changed)
	if !errors.Is(err, arrapi.ErrCommandOutcomeUnknown) {
		t.Error("errors.Is(err, ErrCommandOutcomeUnknown) = false")
	}
	if got, ok := errors.AsType[*arrapi.ServerChangedError](err); !ok || got != changed {
		t.Errorf("errors.As(*ServerChangedError) = %v, %v; want the cause", got, ok)
	}
	want := "arrapi: the command's outcome is unknown and it was not re-sent: arrapi: http://sonarr:8989 answered with another version"
	if got := err.Error(); !strings.HasPrefix(got, want) {
		t.Errorf("Error() = %q, want prefix %q", got, want)
	}

	err = fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, noHeader)
	if !errors.Is(err, arrapi.ErrCommandOutcomeUnknown) {
		t.Error("errors.Is(err, ErrCommandOutcomeUnknown) = false")
	}
	if got, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); !ok || got != noHeader {
		t.Errorf("errors.As(*UnsupportedAPIError) = %v, %v; want the cause", got, ok)
	}
}

// TestDecodeErrorCallerBuilt pins Error for a value built outside arrapi: one line.
func TestDecodeErrorCallerBuilt(t *testing.T) {
	cause := errors.New("cause\r\ntext")
	e := &arrapi.DecodeError{Err: cause, Method: "GET", Path: "/api/v3/series\r\nforged", Status: 200}
	const want = "arrapi: decode /api/v3/series  forged: cause  text"
	if got := e.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(e, cause) || errors.Unwrap(e) != cause {
		t.Errorf("Unwrap() = %v, want the cause it holds", errors.Unwrap(e))
	}
	if got := (&arrapi.DecodeError{}).Error(); got != "arrapi: decode : the answer does not decode" {
		t.Errorf("zero DecodeError Error() = %q", got)
	}
	if errors.Unwrap(&arrapi.DecodeError{}) != nil {
		t.Error("zero DecodeError unwraps to a cause")
	}
}

func TestCheckErrorError(t *testing.T) {
	decode := &arrapi.DecodeError{Path: "/api/v3/system/status", ContentType: "application/json"}
	damaged := &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonDamagedAnswer, Want: "Sonarr", Path: "/api/v3/system/status", Err: decode}
	notAPI := &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Want: "Sonarr", Path: "/api/v3/system/status", Err: decode}
	const notAPIText = "arrapi: /api/v3/system/status answered with a web page or other content, not the Sonarr API: check the URL's base path"
	tests := []struct {
		name string
		e    *arrapi.CheckError
		want string
	}{
		{"server over a damaged answer", &arrapi.CheckError{Reason: arrapi.CheckServer, Err: damaged}, damaged.Error()},
		{"not the API over a decode error", &arrapi.CheckError{Reason: arrapi.CheckNotArrAPI, Err: notAPI}, notAPIText},
		{
			"server without a decode error",
			&arrapi.CheckError{Reason: arrapi.CheckServer, Err: &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Want: "Sonarr", Path: "/api/v3/system/status"}},
			notAPIText,
		},
		{"no cause", &arrapi.CheckError{Reason: arrapi.CheckURL}, "arrapi: connection check failed"},
		{"a cause on two lines", &arrapi.CheckError{Reason: arrapi.CheckURL, Err: errors.New("first\nsecond")}, "first second"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.e.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckErrorUnwrap(t *testing.T) {
	cause := &arrapi.StatusError{Code: 502}
	e := &arrapi.CheckError{Reason: arrapi.CheckServer, Err: fmt.Errorf("wrapped: %w", cause)}
	if got, ok := errors.AsType[*arrapi.StatusError](e); !ok || got != cause {
		t.Errorf("errors.As(*StatusError) = %v, %v; want the cause", got, ok)
	}
	if errors.Unwrap(&arrapi.CheckError{}) != nil {
		t.Error("a CheckError without a cause unwraps to one")
	}
}

func TestUnsupportedAPIErrorUnwrap(t *testing.T) {
	decode := &arrapi.DecodeError{Path: "/api/v3/system/status"}
	e := &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Err: decode}
	if got, ok := errors.AsType[*arrapi.DecodeError](e); !ok || got != decode {
		t.Errorf("errors.As(*DecodeError) = %v, %v; want Err", got, ok)
	}
	if errors.Unwrap(&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI}) != nil {
		t.Error("an UnsupportedAPIError without Err unwraps to a cause")
	}
}

func TestGrabErrorError(t *testing.T) {
	se := &arrapi.StatusError{Code: 404, Path: "/api/v3/release", Message: "Couldn't find requested release in cache, try searching again"}
	const seText = "arrapi: /api/v3/release: HTTP 404"
	tests := []struct {
		name string
		e    *arrapi.GrabError
		want string
	}{
		{"not cached", &arrapi.GrabError{Err: se, Reason: arrapi.GrabNotCached}, "arrapi: grab refused (not in the search cache): " + seText},
		{"unmapped", &arrapi.GrabError{Err: se, Reason: arrapi.GrabUnmapped}, "arrapi: grab refused (not mapped): " + seText},
		{"unavailable", &arrapi.GrabError{Err: se, Reason: arrapi.GrabUnavailable}, "arrapi: grab refused (unavailable from the indexer): " + seText},
		{"a reason outside the three", &arrapi.GrabError{Err: se, Reason: 9}, "arrapi: grab refused (refused): " + seText},
		{"the zero reason", &arrapi.GrabError{Err: se}, "arrapi: grab refused (refused): " + seText},
		{"no status", &arrapi.GrabError{Reason: arrapi.GrabNotCached}, "arrapi: grab refused"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.e.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGrabErrorUnwrap(t *testing.T) {
	se := &arrapi.StatusError{Code: 409, Message: "Getting release from indexer failed"}
	var err error = &arrapi.GrabError{Err: se, Reason: arrapi.GrabUnavailable}
	if got, ok := errors.AsType[*arrapi.StatusError](err); !ok || got != se {
		t.Errorf("errors.As(*StatusError) = %v, %v; want Err", got, ok)
	}
	if got, ok := errors.AsType[*arrapi.GrabError](fmt.Errorf("wrapped: %w", err)); !ok || got.Reason != arrapi.GrabUnavailable {
		t.Errorf("errors.As(*GrabError) through a wrap = %v, %v; want the GrabError", got, ok)
	}
	if u := (&arrapi.GrabError{Reason: arrapi.GrabNotCached}).Unwrap(); u != nil {
		t.Errorf("Unwrap() without Err = %#v, want an untyped nil", u)
	}
}

func TestErrorsSpeakPlainly(t *testing.T) {
	for want, err := range map[string]error{
		"The server does not accept the key or the sign-in.":                       &arrapi.StatusError{Code: http.StatusUnauthorized},
		"The answer is larger than allowed.":                                       &arrapi.ResponseTooLargeError{Path: "/api/v3/movie", Limit: 1},
		"The server points to another address, and this app does not follow it.":   &arrapi.RedirectRefusedError{Reason: arrapi.RedirectOtherOrigin, Origin: "https://made-up.example"},
		"The server points from one address to the next too many times.":           &arrapi.RedirectRefusedError{Reason: arrapi.RedirectTooMany},
		"The server wants HTTPS. Change its address to https, and check the port.": &arrapi.RedirectRefusedError{Reason: arrapi.RedirectHTTPSUpgrade},
		"The server gave an answer that was not expected.":                         &arrapi.DecodeError{Path: "/api/v3/movie"},
	} {
		if got := httpclient.Describe(fmt.Errorf("at the start: %w", err)); got != want {
			t.Errorf("httpclient.Describe(%T) = %q, want %q", err, got, want)
		}
	}
}
