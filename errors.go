package arrapi

import (
	"errors"
	"fmt"
	"time"

	"github.com/cplieger/arrapi/v4/internal/decodehook"
	"github.com/cplieger/arrapi/v4/internal/statushook"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/textsafe"
)

func init() {
	statushook.SetRetryAfter = func(err error, d time.Duration) {
		if e, ok := errors.AsType[*StatusError](err); ok {
			e.retryAfter = min(max(d, 0), httpclient.RetryAfterCap)
		}
	}
	decodehook.New = func(f decodehook.Fields) error {
		return &DecodeError{
			Err: f.Err, Method: f.Method, Path: f.Path, ContentType: f.ContentType,
			field: f.Field, reason: f.Reason, Status: f.Status,
		}
	}
}

// StatusError is an answer that is not a success, detection probes included: any status
// but 200 to a GET, any non-2xx to a command.
//
// Attributed is set only on an answer to a read or a command. An answer without the
// header can still come from the server: Sonarr 4, Sonarr 5 before 5.0.0.2701 and Radarr
// send their exception-built errors without it (Sonarr#9161), so false means unknown,
// never "a proxy".
type StatusError struct {
	Message    string // the server's one-line message, key redacted, at most 512 bytes (error-model "message", else ProblemDetails "title"); "" when none or when Body was cut
	Body       string // the capture: key redacted, sanitized keeping CR and LF (safe for a sink that escapes them), at most 64 KiB, ending in "..." when cut
	Path       string // the request path without its query; a detection probe of an announced generation arrapi does not declare reads /api/{current}/system/status
	Code       int
	retryAfter time.Duration
	Attributed bool // the answer carried the X-Application-Version of the detection the request was sent on, which a proxy can copy; false for a detection probe's answer and for the Status inside a *ServerChangedError
}

var (
	_ httpclient.Transient      = (*StatusError)(nil)
	_ httpclient.RetryAfterHint = (*StatusError)(nil)
)

// Error renders "arrapi: <path>: HTTP <code>" on one line: each rune of Path unsafe in
// a single-line sink becomes a space. Message and Body hold the captured answer's text.
func (e *StatusError) Error() string {
	return fmt.Sprintf("arrapi: %s: HTTP %d", textsafe.SanitizeSingleLine(e.Path), e.Code)
}

// Is matches target for Code as [httpclient.StatusError.Is] does.
func (e *StatusError) Is(target error) bool {
	se := httpclient.StatusError{Code: e.Code}
	return se.Is(target)
}

// IsTransient reports [httpclient.StatusError.IsTransient] for Code.
func (e *StatusError) IsTransient() bool {
	se := httpclient.StatusError{Code: e.Code}
	return se.IsTransient()
}

// RetryAfterHint is the answer's capped Retry-After; 0 when it carried none.
func (e *StatusError) RetryAfterHint() time.Duration { return e.retryAfter }

// GrabReason is why an arr refused a grab, read from its status and its own message.
type GrabReason int

// The reasons an arr gives for a refused grab.
const (
	GrabNotCached   GrabReason = iota + 1 // 404: the release left the arr's 30-minute search cache; search again
	GrabUnmapped                          // 404: the arr could not map the release onto a series and episodes, or a movie
	GrabUnavailable                       // 409: the arr could not get the release from the indexer
)

// GrabError is a grab the arr refused for a reason it explained. Err is the refusal,
// with its code and the arr's message, so errors.As reaches *StatusError as for any
// other refusal. Only an answer whose code and message are the arr's own sentences for
// the reason is a GrabError; any other refused grab is a plain *StatusError.
type GrabError struct {
	Err    *StatusError
	Reason GrabReason
}

// Error is "arrapi: grab refused (<reason words>): " followed by Err's text; the words
// are "refused" for a Reason outside the three, and the text is "arrapi: grab refused"
// alone when Err is nil.
func (e *GrabError) Error() string {
	if e.Err == nil {
		return "arrapi: grab refused"
	}
	return "arrapi: grab refused (" + e.Reason.words() + "): " + e.Err.Error()
}

// Unwrap returns Err, or nil when Err is nil.
func (e *GrabError) Unwrap() error {
	if e.Err == nil {
		return nil
	}
	return e.Err
}

func (r GrabReason) words() string {
	switch r {
	case GrabNotCached:
		return "not in the search cache"
	case GrabUnmapped:
		return "not mapped"
	case GrabUnavailable:
		return "unavailable from the indexer"
	}
	return "refused"
}

// ResponseTooLargeError is an answer whose body exceeds the cap for its path. The body
// is rejected, never decoded cut.
type ResponseTooLargeError struct {
	Path  string
	Limit int64
}

func (e *ResponseTooLargeError) Error() string {
	return fmt.Sprintf("arrapi: %s: response exceeds %d-byte limit", e.Path, e.Limit)
}

// RedirectReason says why arrapi refused to follow a redirect.
type RedirectReason int

// The reasons a redirect is refused.
const (
	RedirectOtherOrigin  RedirectReason = iota + 1 // the target is another scheme, host or port
	RedirectHTTPSUpgrade                           // the target is https on the same host, so the URL to configure is the https one
	RedirectTooMany                                // the hop cap refused it
)

// RedirectRefusedError is a redirect arrapi did not follow, so the X-Api-Key net/http
// forwards across a redirect never reached the target. Origin and URL carry no path or
// query of the target, and both are text to show rather than values to parse: an API
// key the target's origin held reads [redacted], an origin over 255 bytes is cut with a
// trailing marker, and URL is that origin with the base URL's path appended. Error cuts
// each of the two at 255 bytes as it renders it, so a value a caller set is bounded too.
type RedirectRefusedError struct {
	Path     string // the request path arrapi built for the call, relative to the base URL, never a redirect target's
	Origin   string // scheme://host[:port] of the refused target
	URL      string // the URL to configure, the base URL's path included; "" unless Reason is RedirectHTTPSUpgrade
	Followed int    // the redirects followed before the refused one
	Reason   RedirectReason
}

// Error names the path and the fix: the hop cap, the URL to configure for an upgrade to
// https, or the refused origin.
func (e *RedirectRefusedError) Error() string {
	path := textsafe.SanitizeSingleLine(e.Path)
	switch e.Reason {
	case RedirectTooMany:
		return fmt.Sprintf("arrapi: %s stopped after %d redirects", path, e.Followed)
	case RedirectHTTPSUpgrade:
		return fmt.Sprintf("arrapi: %s redirects to %s: change the url to %s", path, originText(e.Origin), originText(e.URL))
	default:
		return fmt.Sprintf("arrapi: %s redirect to %s refused", path, originText(e.Origin))
	}
}

// DecodeError is an answer arrapi accepted whose body did not decode into the type the
// call reads or, for a file read, an answer that is empty or not the media type the
// call reads. Its own fields and its Error text hold no byte of the body: Error renders
// arrapi's own sentence, naming the path, a field the type declares and the Go type.
// Err is the one exception: when it is a *json.SyntaxError, its text quotes the one
// invalid character or escape sequence, at most 12 bytes, escaped by Go's quoting. No
// Offset reaches Err, since an answer's bytes or a field type can choose it.
type DecodeError struct {
	Err         error  // the decoder's error as Unwrap describes it, or nil
	Method      string // the request method; "GET" on every DecodeError arrapi returns; a logged one from a command's answer says "POST"
	Path        string // the request path relative to the base URL, without its query, as StatusError.Path carries it
	ContentType string // the answer's Content-Type media type for display: parameters dropped, case kept, key redacted, single-line, at most 64 bytes; "" when absent; a status answer's kind is its UnsupportedReason, not this
	field       string
	reason      string
	Status      int // the answer's HTTP status; 200 for every DecodeError arrapi returns, since a read or probe accepts only 200
}

// Error renders "arrapi: decode <path>: [field <field>: ]<reason>" on one line, with
// "the answer does not decode" as the reason of a value built outside arrapi. It
// never renders Err.
func (e *DecodeError) Error() string {
	reason := e.reason
	if reason == "" {
		reason = "the answer does not decode"
	}
	path := textsafe.SanitizeSingleLine(e.Path)
	if e.field != "" {
		return "arrapi: decode " + path + ": field " + e.field + ": " + reason
	}
	return "arrapi: decode " + path + ": " + reason
}

// Unwrap returns Err: a *json.SyntaxError with its text and no offset, a
// *json.UnmarshalTypeError rebuilt from its kind word, the declared field path and a
// Go type the call's target declares, or nil: for any other decoder error, a null
// answer or item, a refused file, and whenever its text would render the client's key.
func (e *DecodeError) Unwrap() error { return e.Err }

// UnsupportedReason says why a server cannot be read. Detection judges a status path's
// 200 answer in this order and stops at the first reason that holds: ReasonDamagedAnswer
// or ReasonNotAPI, ReasonWrongApp, ReasonNoVersionHeader, then the version reasons, which
// read the major of its X-Application-Version.
type UnsupportedReason int

// The reasons a server cannot be read.
const (
	// ReasonV5Unreachable: a Sonarr client's status probe of an announced generation v5 or
	// later answered 404; or, with /api hidden, /api/v5/system/status answered 404 and the
	// /api/v3 status passed the other checks at a header major of 5 or later. A 404 with
	// another server version's header is a *ServerChangedError instead.
	ReasonV5Unreachable UnsupportedReason = iota + 1
	// ReasonUnsupportedVersion: a Sonarr status at a major no API that answered serves:
	// /api/v3 at a major below 4, or at 5 or later where /api announced current v3 and no
	// v5; with /api hidden, /api/v5 at a major below 5.
	ReasonUnsupportedVersion
	// ReasonUnknownGeneration: /api announced no generation arrapi reads at the status's
	// major: for Radarr no v3 among current and deprecated; for Sonarr a current other
	// than v3 where v5 is not listed or the major is below 5.
	ReasonUnknownGeneration
	// ReasonWrongApp: the status names an application and a version, and the application
	// is not the client's, ASCII case aside.
	ReasonWrongApp
	// ReasonNotAPI: the 200 body is no status: it does not decode and is no
	// ReasonDamagedAnswer (a web page), it is over the cap, or it decodes with an empty
	// appName or version (another API's JSON).
	ReasonNotAPI
	// ReasonNoVersionHeader: a status naming the client's application and a version came
	// without a single well-formed X-Application-Version; also a successful data or command answer without
	// one, which a command's error wraps in ErrCommandOutcomeUnknown.
	ReasonNoVersionHeader
	// ReasonDamagedAnswer: the 200 body, as sent, has a JSON media type (application/json or
	// a +json type, ASCII case aside), was read whole within the cap, and has a JSON syntax
	// error, whatever its *DecodeError's ContentType and Err show.
	ReasonDamagedAnswer
)

// UnsupportedAPIError says the server answered but cannot be read; Error names the fix.
// App, Version, Current and Deprecated are server text with the client's API key redacted,
// single-line and at most 64 bytes each.
type UnsupportedAPIError struct {
	Err        error    // ReasonNotAPI: the status answer's *DecodeError, its *ResponseTooLargeError when the body was over the cap, or nil when the body decoded but named no application or version; ReasonDamagedAnswer: the status answer's *DecodeError; nil for every other reason
	App        string   // appName the server reported; "" when unknown
	Version    string   // its version; "" when unknown
	Current    string   // /api "current"; "" when /api was not readable
	Want       string   // "Sonarr" or "Radarr"
	Path       string   // the request path that answered, relative to the base URL; /api/{current}/system/status for an announced generation arrapi does not declare
	Deprecated []string // /api "deprecated": its well-formed tokens ("v" and 1 to 3 digits), at most 8
	Reason     UnsupportedReason
}

// Unwrap returns Err.
func (e *UnsupportedAPIError) Unwrap() error { return e.Err }

// Error renders one line naming the fix, holding no value the server sent: an
// application name renders only when it is identical to a constant arrapi declares,
// and App, Version, Current and Deprecated are otherwise fields a caller reads
// deliberately. A ReasonV5Unreachable's claim follows Path, the status path that
// answered 404 or, for the hidden arm, the /api/v3 one that answered.
func (e *UnsupportedAPIError) Error() string {
	want, path := textsafe.SanitizeSingleLine(e.Want), textsafe.SanitizeSingleLine(e.Path)
	switch e.Reason {
	case ReasonV5Unreachable:
		switch e.Path {
		case pathV3Status:
			return fmt.Sprintf("arrapi: /api/v5/system/status answers 404 while /api/v3 answers as %s 5 or later, and arrapi reads Sonarr 5 and later only over /api/v5: let /api/v5 through the reverse proxy", want)
		case pathV5Status:
			return "arrapi: the server announces API v5 but /api/v5/system/status answers 404: let /api/v5 through the reverse proxy"
		}
		return "arrapi: the server announces an API generation arrapi does not declare, and its status path answers 404"
	case ReasonUnsupportedVersion:
		return fmt.Sprintf("arrapi: this %s version is not supported: arrapi reads Sonarr 4 over /api/v3 and Sonarr 5 and later over /api/v5", want)
	case ReasonUnknownGeneration:
		return fmt.Sprintf("arrapi: %s announces an API generation arrapi does not implement", want)
	case ReasonWrongApp:
		if app, owned := ownedApp(e.App); owned {
			return fmt.Sprintf("arrapi: the URL answers as %s, not %s", app, want)
		}
		return fmt.Sprintf("arrapi: the URL does not answer as %s", want)
	case ReasonNotAPI:
		return fmt.Sprintf("arrapi: %s answered with a web page or other content, not the %s API: check the URL's base path", path, want)
	case ReasonDamagedAnswer:
		return fmt.Sprintf("arrapi: %s answered with JSON that is cut or malformed, not a whole %s status: the server or a proxy in front of it failed", path, want)
	case ReasonNoVersionHeader:
		return fmt.Sprintf("arrapi: %s's answer to %s carries no X-Application-Version, which arrapi needs to tell server versions apart: let the header through the reverse proxy", want, path)
	default:
		return fmt.Sprintf("arrapi: %s: the %s API cannot be read (reason %d)", path, want, e.Reason)
	}
}

// The status paths detection probes, as UnsupportedAPIError.Path carries them.
const (
	pathV3Status = "/api/v3/system/status"
	pathV5Status = "/api/v5/system/status"
)

// ownedApp is the application name arrapi declares that s equals, and false for any
// other value.
func ownedApp(s string) (string, bool) {
	switch s {
	case AppSonarr:
		return AppSonarr, true
	case AppRadarr:
		return AppRadarr, true
	}
	return "", false
}

// ServerChangedError says an answer to this client came from another server version
// than the detection it relied on, or carried no version: the server behind the URL
// changed or can no longer be confirmed. A later call uses a current detection or
// detects again; a pinned read returns it until an answer from the pinned version
// reaches the client again. Origin, From and To have the client's API key redacted.
type ServerChangedError struct {
	Status *StatusError // the answer when it was not a success; nil otherwise
	Origin string       // scheme://host[:port] of the configured base URL; the only location Error renders
	Path   string       // the path arrapi built for the call or probe, never a redirect target's
	From   string       // the X-Application-Version the request or the detection relied on
	To     string       // the version that answered, set only when it differs from the version the request relied on, though the presented strings can still read alike; "" when no other version answered (an answer without one, or a failed detection)
}

// Error names Origin and the versions, never Path: a server change when To is set,
// else that From is no longer confirmed.
func (e *ServerChangedError) Error() string {
	origin := originText(e.Origin)
	from := serverText(e.From)
	if e.To != "" {
		return fmt.Sprintf("arrapi: %s answered with version %s, but version %s also answered this client: the server behind the URL changed", origin, serverText(e.To), from)
	}
	return fmt.Sprintf("arrapi: %s: version %s is no longer confirmed (an answer without X-Application-Version, a detection that failed, or another answer since): a later call uses a current detection or detects again", origin, from)
}

// Unwrap returns Status, or nil when the answer was a success.
func (e *ServerChangedError) Unwrap() error {
	if e.Status == nil {
		return nil
	}
	return e.Status
}

// ErrCommandOutcomeUnknown is the fail-open verdict: it is wrapped by a command's
// error when the command may have run, and it was not re-sent: a 2xx from another
// version or without the header, a header-less 502 or 504, and a transport failure
// with no proof that the request never left (a reply lost after it went out, a write
// cut short, an attempt through a caller's http.Client whose RoundTripper reports no
// connection event, since no observation is not a proof). Any other non-success
// answer carries neither verdict: its *StatusError or *ServerChangedError is the outcome.
var ErrCommandOutcomeUnknown = errors.New("arrapi: the command's outcome is unknown and it was not re-sent")

// ErrCommandNotSent is wrapped by a command's error only on positive proof that the
// request never left the process, so the command certainly did not run: either nothing
// was handed to a round tripper (a command whose detection went stale is refused so,
// wrapping a *ServerChangedError), or the connection hooks fired for a dial that
// produced no connection. A request that may have reached the server is never classified this
// way, however unlikely its delivery, and neither is one whose transport reported
// nothing either way; ErrCommandOutcomeUnknown is both of those cases.
var ErrCommandNotSent = errors.New("arrapi: the command was not sent")

// CheckReason says what a failed connection check found to fix. A check takes the first
// that holds, in this order: CheckKey for a key New refuses, the reason of an
// *UnsupportedAPIError, a body read failure, a *ServerChangedError, the code of a
// *StatusError, then CheckURL. Each is matched in the error's tree.
type CheckReason int

// The reasons a connection check fails.
const (
	// CheckKey: New refuses the key, or a *StatusError has code 401 or 403.
	CheckKey CheckReason = iota + 1
	// CheckBasePath: a *StatusError has code 404.
	CheckBasePath
	// CheckURL: New refuses the URL, a *StatusError has code 400, which a TLS port can send
	// to a plain http:// request, or no other reason holds: a dial, DNS, TLS or redirect
	// failure, a sign-in portal on another origin, or the 5 s bound ending before the
	// failing probe's answer arrived.
	CheckURL
	// CheckWrongApp: ReasonWrongApp.
	CheckWrongApp
	// CheckUnsupported: any other reason of an *UnsupportedAPIError: ReasonV5Unreachable,
	// ReasonUnsupportedVersion, ReasonUnknownGeneration or ReasonNoVersionHeader.
	CheckUnsupported
	// CheckNotArrAPI: ReasonNotAPI, which a same-origin sign-in page answering 200 gives.
	CheckNotArrAPI
	// CheckServer: ReasonDamagedAnswer, a *ServerChangedError, a *StatusError with a code
	// other than 400, 401, 403 and 404, or a failure to read an accepted (200) probe
	// answer's body, the 5 s bound ending mid-body included.
	CheckServer
)

// CheckError is a failed connection check: Reason says what to fix, Err is the
// failure the check met, which errors.Is and errors.As reach.
type CheckError struct {
	Err    error
	Reason CheckReason
}

// Error renders Err's text on one line, and "arrapi: connection check failed" when Err
// is nil.
func (e *CheckError) Error() string {
	if e.Err == nil {
		return "arrapi: connection check failed"
	}
	return textsafe.SanitizeSingleLine(e.Err.Error())
}

// Unwrap returns Err.
func (e *CheckError) Unwrap() error { return e.Err }

const (
	// maxServerTextBytes matches the bound internal/transport owns (ServerTextBytes).
	maxServerTextBytes = 64
	maxOriginBytes     = 255
)

func serverText(s string) string {
	text, _ := textsafe.SanitizeSingleLineCapped(s, maxServerTextBytes, "...")
	return text
}

func originText(s string) string {
	text, _ := textsafe.SanitizeSingleLineCapped(s, maxOriginBytes, "...")
	return text
}
