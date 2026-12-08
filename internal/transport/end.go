package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"

	"github.com/cplieger/arrapi/v3"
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
	det    *Detection
	run    *ProbeRun
	path   string // with its query
	shown  string // the path every error and the State carry, without the query
	method string
	media  string // a file read's media type; "" for a JSON body
	body   []byte
	limit  int64
	call   Call
}

// Probe sends one detection GET of path for run r and decodes a 1 MiB answer into out
// when Decide accepts it, judged against the run's running Identity. shown, without its
// query, is the path its errors, logs and the State carry: a probe path can embed a
// server's token, so the caller passes a shown path that holds none.
func (c *Client) Probe(ctx context.Context, r *ProbeRun, path, shown string, out any) (Meta, Result) {
	return c.send(ctx, &attempt{call: CallProbe, run: r, path: path, shown: stripQuery(shown), method: http.MethodGet, limit: MaxObjectBytes, out: out})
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
	return c.post(ctx, d, path, body, nil)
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
	r := c.post(ctx, d, path, body, &answer)
	if r.Verdict != VerdictAccept {
		return 0, r
	}
	return answer.ID, r
}

// post sends a command; answer nil discards the accepted answer unread.
func (c *Client) post(ctx context.Context, d *Detection, path string, body any, answer *CommandAnswer) Result {
	data, err := json.Marshal(body)
	if err != nil {
		return Result{Err: fmt.Errorf("arrapi: encode %s: %w", stripQuery(path), err), Path: stripQuery(path), Verdict: VerdictTransport, Next: NextDone}
	}
	a := &attempt{call: CallMutation, det: d, path: path, shown: stripQuery(path), method: http.MethodPost, body: data}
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

func (c *Client) send(ctx context.Context, a *attempt) (Meta, Result) {
	t := newTag(a.shown, a.det, a.run)
	actx, cancel := httpclient.ContextWithDefaultTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	var body io.Reader = http.NoBody
	if a.body != nil {
		body = bytes.NewReader(a.body)
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(withTag(actx, t), t.trace()), a.method, c.base+a.path, body)
	if err != nil {
		// net/url's parse error quotes the whole URL, the key a caller-built path can carry included.
		err = c.leaving(fmt.Errorf("arrapi: build request %s: %w", t.path, httpclient.LogSafeError(err)))
		return Meta{}, Result{Err: err, Path: t.path, Verdict: VerdictTransport, Next: NextDone}
	}
	req.Header.Set(headerAPIKey, c.key.Reveal())
	req.Header.Set("User-Agent", userAgent)
	client := c.data
	if a.call == CallMutation {
		req.Header.Set("Content-Type", "application/json")
		client = c.cmd
	}

	resp, doErr := client.Do(req) //nolint:bodyclose // every verdict arm below reads, captures or discards it
	end, resp, endErr := c.endAttempt(ctx, actx, t, resp, doErr)
	var meta Meta
	if end.Kind == EndAnswer {
		meta.AppVersion, meta.Major, _ = ParseAppVersion(end.Header)
	}
	sent := t.sentOn()
	verdict, next := Decide(sent, a.call, end)
	r := Result{Path: t.path, Verdict: verdict, Next: next, Sent: t.charged, SelfMark: t.heldSelfMark()}
	switch verdict {
	case VerdictAccept:
		if a.call == CallMutation {
			c.acceptCommand(a, resp, sent, t.path)
			break
		}
		readErr, err := c.readInto(a, resp)
		if readErr != nil {
			safe := markAttemptTimeout(ctx, actx, c.safeDoError(t.path, readErr))
			r.Verdict, r.Next = Decide(sent, a.call, End{Kind: EndTransport, Transient: transient(ctx, safe)})
			err = safe
		}
		r.Err = err
	case VerdictAbsent:
		discardBody(resp)
	case VerdictStatus, VerdictUnidentified:
		r.Err = c.answerErr(a, verdict, end, resp, t.path)
	case VerdictChanged:
		r.Err = c.changed(sent, end, resp, t.path, isSuccess(a.call, end.Code))
	case VerdictNoHeader:
		discardBody(resp)
		r.Err = noHeader(sent, t.path)
	case VerdictUnconfirmed:
		discardBody(resp)
		cause := error(noHeader(sent, t.path))
		if _, _, ok := ParseAppVersion(end.Header); ok {
			cause = c.changed(sent, end, nil, t.path, true)
		}
		r.Err = fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, cause)
	case VerdictRefused, VerdictTransport:
		r.Err = commandScoped(a.call, end.Unsent, endErr)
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

// answerErr is a non-success answer's *arrapi.StatusError. A command's header-less 502
// or 504 carries it under ErrCommandOutcomeUnknown, because an intermediary writes
// those about an exchange it may have forwarded (RFC 9110 15.6.3 and 15.6.5).
func (c *Client) answerErr(a *attempt, verdict Verdict, end End, resp *http.Response, path string) error {
	err := c.capture(end.Code, resp, path, attributed(verdict, a.call))
	if verdict == VerdictUnidentified && gatewayAnswer(end.Code) {
		return commandScoped(a.call, false, err)
	}
	return err
}

// gatewayAnswer reports whether code is an intermediary's own answer.
func gatewayAnswer(code int) bool {
	return code == http.StatusBadGateway || code == http.StatusGatewayTimeout
}

// changed builds the error of an answer from another server version: a failure is
// captured into Status, a success's body drained. resp nil leaves no body.
func (c *Client) changed(sent Identity, end End, resp *http.Response, path string, success bool) *arrapi.ServerChangedError {
	v, _, _ := ParseAppVersion(end.Header)
	e := &arrapi.ServerChangedError{
		Origin: c.origin,
		Path:   path,
		From:   c.Present(sent.AppVersion, ServerTextBytes),
		To:     c.Present(v, ServerTextBytes),
	}
	switch {
	case !success:
		e.Status = c.capture(end.Code, resp, path, false)
	case resp != nil:
		discardBody(resp)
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

// heldSelfMark is the self mark the attempt holds at its end, 0 when none.
func (t *tag) heldSelfMark() uint64 {
	if t.holdsSelfMark() {
		return t.selfMark
	}
	return 0
}

// endAttempt selects the attempt's terminal outcome. A header-less recorded 3xx the
// attempt ended on was its last answer, so it marks the detection stale as the
// observer marks a header-less answer, except for an unanchored run, whose arms
// judge its answers.
func (c *Client) endAttempt(ctx, actx context.Context, t *tag, resp *http.Response, err error) (End, *http.Response, error) {
	if err == nil {
		if isFollowable(resp.StatusCode) {
			c.markRecorded(t)
		}
		return End{Kind: EndAnswer, Code: resp.StatusCode, Header: resp.Header}, resp, nil
	}
	if ns, ok := errors.AsType[*notSentError](err); ok {
		return End{Kind: EndNotSent, Unsent: t.unsent()}, nil, ns.err
	}
	safe := c.safeDoError(t.path, err)
	switch {
	case resp != nil:
		// net/http returns the closed 3xx with the policy's refusal, which is never
		// worth sending again.
		c.markRecorded(t)
		return End{Kind: EndTransport, Unsent: t.unsent()}, nil, safe
	case t.rec != nil && !t.rec.forwarded:
		// net/http could not parse Location and discarded the redirect before the
		// policy saw it: the recorded 3xx is the answer.
		c.markRecorded(t)
		return End{Kind: EndAnswer, Code: t.rec.code, Header: t.rec.header}, nil, nil
	}
	marked := markAttemptTimeout(ctx, actx, safe)
	end := End{Kind: EndTransport, Transient: transient(ctx, marked), Unsent: t.unsent()}
	if t.rec != nil && c.markRecorded(t) {
		end.HopFailed = true
	}
	return end, nil, marked
}

// markRecorded marks the detection stale for a header-less recorded 3xx and reports
// whether it did.
func (c *Client) markRecorded(t *tag) bool {
	if t.rec == nil || t.unanchoredProbe() {
		return false
	}
	if _, _, ok := ParseAppVersion(t.rec.header); ok {
		return false
	}
	c.markHeaderless(t)
	return true
}

// markAttemptTimeout marks an expiry of the per-attempt bound under a live caller
// context, which httpclient cannot tell from the caller's own deadline.
func markAttemptTimeout(ctx, actx context.Context, err error) error {
	if actx.Err() != nil && ctx.Err() == nil {
		return httpclient.AttemptTimeout(err)
	}
	return err
}

// transient is httpclient's verdict on a marked error, except that once the caller's
// context has ended no error is transient, whatever it surfaced as.
func transient(ctx context.Context, marked error) bool {
	return ctx.Err() == nil && httpclient.IsTransient(marked)
}
