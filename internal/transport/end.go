package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
)

// Meta is what a probe's caller needs beyond the decoded body.
type Meta struct {
	AppVersion string // the answer's well-formed X-Application-Version; "" when absent, repeated or malformed
	Major      int    // AppVersion's major; 0 when AppVersion is ""
}

// attempt is one request as a public method asked for it.
type attempt struct {
	out    any
	row    func(i int, row []byte) error // GetLibrary's: takes each row of the list; nil for an answer read whole
	det    *Detection
	run    *ProbeRun
	kept   *ErrorBody // ProbeError's: the raw bytes of the failure answer; nil for every other call
	path   string     // with its query
	shown  string     // the path every error and the State carry, without the query
	method string
	media  string // a file read's media type; "" for a JSON body
	body   []byte
	limit  int64
	call   Call
	grab   bool // a grab: its own failure answer is classified, and every failure answer of it masked
}

// Probe sends one detection GET of path for run r and decodes a 1 MiB answer into out
// when Decide accepts it, judged against the run's running Identity. shown, without its
// query, is the path its errors, logs and the State carry: a probe path can embed a
// server's token, so the caller passes a shown path that holds none.
func (c *Client) Probe(ctx context.Context, r *ProbeRun, path, shown string, out any) (Meta, Result) {
	return c.send(ctx, &attempt{call: CallProbe, run: r, path: path, shown: stripQuery(shown), method: http.MethodGet, limit: MaxObjectBytes, out: out})
}

// ErrorBody is the raw body of the failure answer ProbeError met.
type ErrorBody struct {
	Raw   []byte // as read, at most the error window; nil when the read failed
	Whole bool   // Raw is the whole body: false for a body past the window or a failed read
}

// ProbeError is Probe of a path the caller expects a failure answer to, reading a
// success into a value it drops, that also returns the failure answer's raw body. The
// raw bytes are server text, never presented: they can hold the client's key and
// anything else the server wrote, so a caller that keeps them redacts them itself.
func (c *Client) ProbeError(ctx context.Context, r *ProbeRun, path string) (Meta, Result, ErrorBody) {
	var body ErrorBody
	var discard json.RawMessage
	meta, res := c.send(ctx, &attempt{call: CallProbe, run: r, path: path, shown: stripQuery(path), method: http.MethodGet, limit: MaxObjectBytes, out: &discard, kept: &body})
	return meta, res, body
}

// GetJSON sends one attempt and decodes into out only when Decide accepts it; on any other verdict out is left untouched.
func (c *Client) GetJSON(ctx context.Context, d *Detection, path string, limit int64, out any) Result {
	_, r := c.send(ctx, &attempt{call: CallRead, det: d, path: path, shown: stripQuery(path), method: http.MethodGet, limit: limit, out: out})
	return r
}

// GetOnce is GetJSON for a request sent at most once (CallSearch): no outcome is
// retried or moved, and out is decoded only when Decide accepts the answer.
func (c *Client) GetOnce(ctx context.Context, d *Detection, path string, limit int64, out any) Result {
	_, r := c.send(ctx, &attempt{call: CallSearch, det: d, path: path, shown: stripQuery(path), method: http.MethodGet, limit: limit, out: out})
	return r
}

// GetByID is GetJSON for one resource by id (1 MiB); VerdictAbsent, with a nil Err and out untouched, means the item is gone.
func (c *Client) GetByID(ctx context.Context, d *Detection, path string, out any) Result {
	_, r := c.send(ctx, &attempt{call: CallReadByID, det: d, path: path, shown: stripQuery(path), method: http.MethodGet, limit: MaxObjectBytes, out: out})
	return r
}

// GetFile is GetByID for a file: an accepted answer whose media type is mediaType is
// read into *out, at most limit bytes. Another media type, an empty body, or a body
// over limit leaves *out nil and returns, as r.Err, an *arrapi.DecodeError or an
// *arrapi.ResponseTooLargeError; VerdictAbsent, with a nil Err, is an attributed 404.
// A file path embeds a name the server chose, so the path its errors and the State
// carry is presented.
func (c *Client) GetFile(ctx context.Context, d *Detection, path string, limit int64, mediaType string, out *[]byte) Result {
	_, r := c.send(ctx, &attempt{call: CallReadByID, det: d, path: path, shown: c.Present(stripQuery(path), ServerTextBytes), method: http.MethodGet, media: mediaType, limit: limit, out: out})
	return r
}

// Post sends one command attempt with body as JSON, through the client that follows no
// redirect; any 2xx Decide attributes is its success, and its body is not decoded.
func (c *Client) Post(ctx context.Context, d *Detection, path string, body any) Result {
	return c.post(ctx, d, path, body, nil, false)
}

// PostGrab is Post for a grab. Its own failure answer is a *arrapi.GrabError when its
// status and raw message are an arr's refusal of a grab (grabfail.Reason), and a
// *arrapi.StatusError otherwise; the Message and Body of every failure answer it
// gets, the one inside a *arrapi.ServerChangedError included, are masked from their
// first magnet link to their end (grabfail.MaskText, grabfail.MaskBody).
func (c *Client) PostGrab(ctx context.Context, d *Detection, path string, body any) Result {
	return c.post(ctx, d, path, body, nil, true)
}

// CommandAnswer is the one member PostCommand decodes from a command resource.
type CommandAnswer struct {
	ID int `json:"id"`
}

// PostCommand is Post for a command whose accepted answer is the server's command
// resource, and returns that resource's id. The read is best-effort: an answer that
// cannot be read or decoded within MaxObjectBytes, or whose id is below 1, gives id 0,
// the accepted Result with a nil Err, and one Warn record naming the path and why.
// Every other verdict gives id 0 and its Result, as Post does.
func (c *Client) PostCommand(ctx context.Context, d *Detection, path string, body any) (int, Result) {
	var answer CommandAnswer
	r := c.post(ctx, d, path, body, &answer, false)
	if r.Verdict != VerdictAccept {
		return 0, r
	}
	return answer.ID, r
}

// post sends a command; answer nil discards the accepted answer without decoding it.
func (c *Client) post(ctx context.Context, d *Detection, path string, body any, answer *CommandAnswer, grab bool) Result {
	data, err := json.Marshal(body)
	if err != nil {
		return Result{Err: fmt.Errorf("arrapi: encode %s: %w", stripQuery(path), err), Path: stripQuery(path), Verdict: VerdictTransport, Next: NextDone}
	}
	a := &attempt{call: CallMutation, det: d, path: path, shown: stripQuery(path), method: http.MethodPost, body: data, grab: grab}
	if answer != nil {
		a.out, a.limit = answer, MaxObjectBytes
	}
	_, r := c.send(ctx, a)
	return r
}

func stripQuery(path string) string {
	p, _, _ := strings.Cut(path, "?")
	return p
}

// attributed reports whether a *StatusError from verdict on call carries the
// detection's header. An anchored probe's answer can carry the run's header and still
// be VerdictStatus, so a probe's never counts: Attributed is a read's or a command's.
func attributed(verdict Verdict, call Call) bool {
	return verdict == VerdictStatus && call != CallProbe
}

func (c *Client) clientFor(call Call) *http.Client {
	switch call {
	case CallMutation:
		return c.cmd
	case CallSearch:
		return c.search
	default:
		return c.data
	}
}

// unusedBodyTime bounds the reading of a body nobody needs, so a server that hangs after
// the first line of its answer does not take the call's whole time.
const unusedBodyTime = time.Second

// limitBody leaves its time to an accepted answer with a result to fill, and to a grab's
// refusal, whose text gives the reason.
func limitBody(verdict Verdict, a *attempt, cancel func()) (stop func()) {
	if verdict == VerdictAccept && a.out != nil || verdict != VerdictAccept && a.grab {
		return func() {}
	}
	t := time.AfterFunc(unusedBodyTime, cancel)
	return func() { t.Stop() }
}

// bound is ctx within an attempt's own limits: Config.Timeout where ctx has no deadline,
// and the Timeout of the caller's client.
func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	actx, stop := httpclient.ContextWithDefaultTimeout(ctx, c.cfg.Timeout)
	var cancel context.CancelFunc
	if c.ownTimeout > 0 {
		actx, cancel = context.WithTimeout(actx, c.ownTimeout)
	} else {
		actx, cancel = context.WithCancel(actx)
	}
	return actx, func() { cancel(); stop() }
}

func (c *Client) send(ctx context.Context, a *attempt) (Meta, Result) {
	t := newTag(a.shown, a.det, a.run)
	actx, cancel := c.bound(ctx)
	defer cancel()

	var body io.Reader = http.NoBody
	if a.body != nil {
		body = bytes.NewReader(a.body)
	}
	req, err := http.NewRequestWithContext(withTag(actx, t), a.method, c.base+a.path, body)
	if err != nil {
		// net/url's parse error quotes the whole URL, the key a caller-built path can carry included.
		err = c.leaving(fmt.Errorf("arrapi: build request %s: %w", t.path, httpclient.LogSafeError(err)))
		return Meta{}, Result{Err: err, Path: t.path, Verdict: VerdictTransport, Next: NextDone}
	}
	req.Header.Set(headerAPIKey, c.key.Reveal())
	req.Header.Set("User-Agent", userAgent)
	if a.call == CallMutation {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, doErr := c.clientFor(a.call).Do(req) //nolint:bodyclose // every verdict arm below reads, captures or discards it
	end, resp, f := c.endAttempt(ctx, actx, t, resp, doErr)
	var meta Meta
	if end.Kind == EndAnswer {
		meta.AppVersion, meta.Major, _ = ParseAppVersion(end.Header)
	}
	sent := t.sentOn()
	verdict, next := Decide(sent, a.call, end)
	r := Result{Path: t.path, Verdict: verdict, Next: next, Sent: t.charged}
	defer limitBody(verdict, a, cancel)()
	switch verdict {
	case VerdictAccept:
		if a.call == CallMutation {
			c.acceptCommand(a, resp, sent, t.path)
			break
		}
		broken, readErr, err := c.readInto(a, resp)
		if readErr != nil {
			read := c.fail(ctx, actx, t.path, readErr, true)
			r.Verdict, r.Next = Decide(sent, a.call, End{Kind: EndTransport, Transient: read.transient})
			err, r.Cause, r.RetryAfter = read.err, read.cause, read.retryAfter
		}
		r.Err, r.BrokenJSON = err, broken
	case VerdictAbsent:
		discardBody(resp)
	case VerdictStatus, VerdictUnidentified:
		c.answerErr(a, verdict, end, resp, &r)
	case VerdictChanged:
		c.changedErr(a, sent, end, resp, &r)
	case VerdictNoHeader:
		// The server of the detection writes the header on every success, so somebody else
		// answers here: the next call finds out who.
		c.MarkUnknown(t.path, t.admitted)
		discardBody(resp)
		r.Err = noHeader(sent, t.path)
	case VerdictUnconfirmed:
		discardBody(resp)
		cause := error(noHeader(sent, t.path))
		if _, _, ok := ParseAppVersion(end.Header); ok {
			cause = c.changed(sent, end, t.path)
		}
		r.Err = fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, cause)
	case VerdictRefused, VerdictTransport:
		r.Err, r.Cause, r.RetryAfter = commandScoped(a.call, end.Unsent, f.err), f.cause, f.retryAfter
	}
	return meta, r
}

// commandScoped wraps cause in a command's verdict on whether the server may have run
// it: certainly not sent when the attempt proved no request byte was written, outcome
// unknown otherwise. Only a command gets one, because only a command's repeat is
// unsafe: a read, a by-id read and an interactive search are GETs, and their cause
// leaves transport as it is.
func commandScoped(call Call, unsent bool, cause error) error {
	switch {
	case call != CallMutation:
		return cause
	case unsent:
		return fmt.Errorf("%w: %w", arrapi.ErrCommandNotSent, cause)
	}
	return fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, cause)
}

// answerErr sets r's error to a non-success answer's *arrapi.StatusError, under a
// *arrapi.GrabError when a grab's answer is the arr's refusal, and r's facts to the
// answer's. A command's header-less 502 or 504 carries it under
// ErrCommandOutcomeUnknown, because an intermediary writes those about an exchange it
// may have forwarded (RFC 9110 15.6.3 and 15.6.5).
func (c *Client) answerErr(a *attempt, verdict Verdict, end End, resp *http.Response, r *Result) {
	mode := capturePlain
	if a.grab {
		mode = captureGrab
	}
	got := c.capture(mode, end, resp, r.Path, attributed(verdict, a.call))
	if a.kept != nil {
		*a.kept = ErrorBody{Raw: []byte(got.raw), Whole: got.whole}
	}
	r.Err, r.Status, r.RetryAfter = got.err, end.Code, got.err.RetryAfter
	if got.grab != 0 {
		r.Err = &arrapi.GrabError{Err: got.err, Reason: got.grab}
	}
	if verdict == VerdictUnidentified && gatewayAnswer(end.Code) {
		r.Err = commandScoped(a.call, false, r.Err)
	}
}

// gatewayAnswer reports whether code is an intermediary's own answer after it may have
// passed the request on; 520 and 524 are Cloudflare's.
func gatewayAnswer(code int) bool {
	return code == http.StatusBadGateway || code == http.StatusGatewayTimeout || code == 520 || code == 524
}

// changedErr sets r's error to the error of an answer from another server version: a
// failure is captured into its Status (masked for a grab, never classified) and r's
// facts, a success's body drained. resp nil leaves no body.
func (c *Client) changedErr(a *attempt, sent Identity, end End, resp *http.Response, r *Result) {
	e := c.changed(sent, end, r.Path)
	r.Err = e
	switch {
	case !isSuccess(a.call, end.Code):
		mode := capturePlain
		if a.grab {
			mode = captureNested
		}
		got := c.capture(mode, end, resp, r.Path, false)
		e.Status, r.Status, r.RetryAfter = got.err, end.Code, got.err.RetryAfter
	case resp != nil:
		discardBody(resp)
	}
}

// changed is the error of an answer from another server version, with no Status. To
// is set only when the raw version differs from the one sent: both are presented, so
// two versions can render alike.
func (c *Client) changed(sent Identity, end End, path string) *arrapi.ServerChangedError {
	v, _, _ := ParseAppVersion(end.Header)
	e := &arrapi.ServerChangedError{
		Origin: c.origin,
		Path:   path,
		From:   c.Present(sent.AppVersion, ServerTextBytes),
	}
	if v != sent.AppVersion {
		e.To = c.Present(v, ServerTextBytes)
	}
	return e
}

// isSuccess is Decide's success: exactly 200 to a GET, any 2xx to a command.
func isSuccess(call Call, code int) bool {
	if call == CallMutation {
		return code >= 200 && code <= 299
	}
	return code == http.StatusOK
}

func noHeader(sent Identity, path string) *arrapi.UnsupportedAPIError {
	return &arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNoVersionHeader, App: sent.App, Want: sent.App, Path: path}
}

// endAttempt selects the attempt's terminal outcome.
func (c *Client) endAttempt(ctx, actx context.Context, t *tag, resp *http.Response, err error) (End, *http.Response, failure) {
	if err == nil {
		return End{Kind: EndAnswer, Code: resp.StatusCode, Header: resp.Header}, resp, failure{}
	}
	if ns, ok := errors.AsType[*notSentError](err); ok {
		return End{Kind: EndNotSent, Unsent: t.unsent(err)}, nil, failure{err: ns.err}
	}
	switch {
	case resp != nil:
		// net/http returns the closed 3xx with the policy's refusal, which is never
		// worth sending again.
		return End{Kind: EndTransport, Unsent: t.unsent(err)}, nil, failure{
			cause: httpclient.CauseOf(err), retryAfter: retryAfterOf(err), err: c.safeDoError(t.path, err),
		}
	case t.rec != nil && !t.rec.forwarded && actx.Err() == nil:
		// net/http could not parse Location and discarded the redirect before the
		// policy saw it: the recorded 3xx is the answer.
		return End{Kind: EndAnswer, Code: t.rec.code, Header: t.rec.header}, nil, failure{}
	}
	f := c.fail(ctx, actx, t.path, err, false)
	return End{Kind: EndTransport, Transient: f.transient, Unsent: t.unsent(err)}, nil, f
}

// bodyReadError marks the failure to read the body of an answer the attempt accepted.
type bodyReadError struct{ err error }

func (e *bodyReadError) Error() string { return e.err.Error() }
func (e *bodyReadError) Unwrap() error { return e.err }

// IsBodyRead reports whether err holds the failure to read an accepted answer's body.
func IsBodyRead(err error) bool {
	_, ok := errors.AsType[*bodyReadError](err)
	return ok
}

type failure struct {
	err        error
	retryAfter time.Duration
	cause      httpclient.Cause
	transient  bool
}

// fail reads the facts of raw, a Do error or, with body set, an accepted answer's
// body-read error that IsBodyRead then reports, then makes raw safe. httpclient reads
// a bare deadline as the caller's, so an attempt bound that ended under a live caller
// marks both the classified and the returned error; once the caller's context has
// ended no error is transient.
func (c *Client) fail(ctx, actx context.Context, path string, raw error, body bool) failure {
	mark := func(err error) error { return err }
	if actx.Err() != nil && ctx.Err() == nil {
		mark = httpclient.AttemptTimeout
	}
	marked := mark(raw)
	f := failure{
		cause:      httpclient.CauseOf(marked),
		retryAfter: retryAfterOf(marked),
		transient:  ctx.Err() == nil && httpclient.IsTransient(marked),
	}
	safe := c.safeDoError(path, raw)
	if body {
		safe = &bodyReadError{safe}
	}
	f.err = mark(safe)
	return f
}

// retryAfterOf is the RetryAfterHint err carries, clamped to [0,
// httpclient.RetryAfterCap]; 0 when it carries none.
func retryAfterOf(err error) time.Duration {
	h, ok := errors.AsType[httpclient.RetryAfterHint](err)
	if !ok {
		return 0
	}
	return clampWait(h.RetryAfterHint())
}

// clampWait bounds a wait an answer or an error asked for to [0,
// httpclient.RetryAfterCap].
func clampWait(d time.Duration) time.Duration {
	return min(max(d, 0), httpclient.RetryAfterCap)
}
