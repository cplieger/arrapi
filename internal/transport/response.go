package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/grabfail"
	"github.com/cplieger/arrapi/v4/internal/statushook"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/jsonx/v2"
	"github.com/cplieger/go/textsafe"
)

// The body bounds. Every body is read through one of them, a file read's caller-given
// limit, or discardBody's.
const (
	maxLibraryBytes   = 1 << 30  // the list of every series or movie, read row by row
	MaxListBytes      = 64 << 20 // any other list answer
	MaxObjectBytes    = 1 << 20  // a single object, a row of the library list, and every detection probe
	maxErrorBodyBytes = 64 << 10 // the capture of an answer that is not a success
	maxMessageBytes   = 512
)

// ServerTextBytes bounds every presented copy of a server string.
const ServerTextBytes = 64

// captureMode says what capture decides on a failure answer beyond its error.
type captureMode int

const (
	capturePlain  captureMode = iota // every answer of every call but a grab
	captureGrab                      // a grab's own answer: classified and masked
	captureNested                    // a grab's failure answer inside a *arrapi.ServerChangedError: masked, never classified
)

// captured is a failure answer as capture read it: the public error, and the facts
// and raw text read before presentation.
type captured struct {
	err        *arrapi.StatusError
	raw        string // the body as read, at most the read window
	whole      bool   // raw is the whole body: read without error and within the window
	retryAfter time.Duration
	grab       arrapi.GrabReason
}

// capture reads a failure's body into the *arrapi.StatusError the caller receives.
// Every decision reads the raw answer: a grab's refusal reason from its raw message
// when its raw body is at most maxErrorBodyBytes, a fixed budget whatever the key or
// the display cut, and a grab's masking, which runs on the raw text before Message
// and Body are presented. resp nil is a redirect net/http discarded, which leaves no
// body; end's header still carries its Retry-After.
func (c *Client) capture(mode captureMode, end End, resp *http.Response, path string, attributed bool) captured {
	got := captured{err: &arrapi.StatusError{Code: end.Code, Path: path, Attributed: attributed}}
	got.retryAfter = clampWait(httpclient.ParseRetryAfter(end.Header.Get("Retry-After")))
	statushook.SetRetryAfter(got.err, got.retryAfter)
	if resp == nil {
		return got
	}
	raw, lost, err := c.readErrorWindow(resp.Body)
	if err != nil {
		return got
	}
	got.raw, got.whole = raw, !lost
	message := rawMessage(raw)
	if mode == captureGrab && !lost && len(raw) <= maxErrorBodyBytes {
		got.grab = grabfail.Reason(end.Code, strings.TrimSpace(message))
	}
	if mode != capturePlain {
		key := c.key.Reveal()
		raw, message = grabfail.MaskBody(raw, key), grabfail.MaskText(message, key)
	}
	body, cut := c.redactErrorBody(strings.TrimSpace(raw), lost)
	got.err.Body = body
	if !cut && message != "" {
		got.err.Message = c.Present(message, maxMessageBytes)
	}
	return got
}

// readErrorWindow reads an error body, closing it, through a window longer than the
// cap by the key's length, so a key straddling the cap is still read whole; lost
// reports that bytes past the window were dropped. The text is raw, never presented.
func (c *Client) readErrorWindow(body io.ReadCloser) (raw string, lost bool, err error) {
	defer body.Close()
	window := maxErrorBodyBytes + len(c.key.Reveal())
	data, err := io.ReadAll(io.LimitReader(body, int64(window)+1))
	if err != nil {
		return "", false, err
	}
	lost = len(data) > window
	if lost {
		data = data[:window]
	}
	return string(data), lost, nil
}

// redactErrorBody sanitizes, redacts, then caps raw error text, keeping its line
// breaks; the cap comes last, so a key straddling it is already gone, and a key the
// read window cut is a trailing prefix cutMarked trims. cut reports that the result is
// not the whole text.
func (c *Client) redactErrorBody(raw string, lost bool) (s string, cut bool) {
	s = c.purge(c.mask(textsafe.Sanitize(raw)))
	if lost || len(s) > maxErrorBodyBytes {
		return c.cutMarked(s, maxErrorBodyBytes), true
	}
	return s, false
}

// ErrorDoc is every member of an error answer arrapi reads: the Sonarr error model's
// message and ProblemDetails' title.
type ErrorDoc struct {
	Message json.RawMessage `json:"message"`
	Title   json.RawMessage `json:"title"`
}

// rawMessage is the server's message in raw, the error text as read: its message,
// else its title, decoded from its JSON string, so it can span lines; "" when raw
// does not decode or neither holds non-blank text.
func rawMessage(raw string) string {
	var doc ErrorDoc
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return ""
	}
	for _, field := range []json.RawMessage{doc.Message, doc.Title} {
		var text string
		if json.Unmarshal(field, &text) == nil && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// readInto returns a failed read as readErr, the raw error, for the caller to judge as
// a transport outcome. broken reports a JSON answer that is not valid JSON; it reads the
// media type as sent, since the error's ContentType is redacted and cut.
func (c *Client) readInto(a *attempt, resp *http.Response) (broken bool, readErr, err error) {
	if a.media != "" {
		readErr, err = c.readFile(a, resp)
		return false, readErr, err
	}
	if a.row != nil {
		readErr, err = c.readRows(a, resp)
		return false, readErr, err
	}
	data, readErr, err := readLimited(a, resp)
	if readErr != nil || err != nil {
		return false, readErr, err
	}
	if err := decodeAnswer(data, a.out); err != nil {
		return isBroken(err) && isJSONMediaType(resp.Header.Get("Content-Type")), nil, c.decodeFailure(a, resp, err)
	}
	return false, nil, nil
}

var errNullAnswer = errors.New("the answer is null")

// decodeAnswer decodes a whole answer and refuses what no server sends: null in place of
// the answer or of a list's item, and a resource without an ID.
func decodeAnswer(data []byte, out any) error {
	// Decoding null leaves a zero value, which would pass as an empty answer; no arr
	// route answers 200 with it (ASP.NET Core answers a null result 204).
	if string(bytes.Trim(data, " \t\r\n")) == "null" {
		return errNullAnswer
	}
	if err := decodeJSON(data, out); err != nil {
		return err
	}
	if i, found := nullListItem(out); found {
		return fmt.Errorf("list item %d is null", i)
	}
	return missingID(out)
}

// decodeJSON decodes data, whose length its caller has bounded, so the count of its
// elements needs no bound of its own.
func decodeJSON(data []byte, out any) error {
	return jsonx.Unmarshal(data, out, jsonx.Limits{MaxBytes: len(data), MaxElements: len(data), RefuseNullItems: true})
}

// isBroken reports an answer that is not valid JSON, whatever type reads it.
func isBroken(err error) bool {
	e, ok := errors.AsType[*jsonx.Error](err)
	return ok && (e.Kind == jsonx.Malformed || e.Kind == jsonx.InvalidUTF8 || e.Kind == jsonx.TrailingData)
}

// readLimited reads at most a.limit bytes of resp's body, mapping httpclient's
// over-cap error to arrapi's and returning any other read error as readErr.
func readLimited(a *attempt, resp *http.Response) (data []byte, readErr, err error) {
	data, rerr := httpclient.ReadLimitedBody(resp.Body, a.limit)
	if rerr != nil {
		if _, ok := errors.AsType[*httpclient.ResponseTooLargeError](rerr); ok {
			return nil, nil, &arrapi.ResponseTooLargeError{Path: a.shown, Limit: a.limit}
		}
		return nil, rerr, nil
	}
	return data, nil, nil
}

// readFile reads a file answer into a.out, a *[]byte, only when its media type is
// a.media and it holds 1 to a.limit bytes; *a.out stays nil otherwise.
func (c *Client) readFile(a *attempt, resp *http.Response) (readErr, err error) {
	ct := resp.Header.Get("Content-Type")
	mediaType, _, perr := mime.ParseMediaType(ct)
	if _, ascii := mediaTypeOf(ct); !ascii || perr != nil || mediaType != a.media {
		discardBody(resp)
		return nil, c.decodeFailure(a, resp, errors.New("the answer is not "+a.media))
	}
	if resp.ContentLength > a.limit {
		discardBody(resp)
		return nil, &arrapi.ResponseTooLargeError{Path: a.shown, Limit: a.limit}
	}
	data, readErr, err := readLimited(a, resp)
	if readErr != nil || err != nil {
		return readErr, err
	}
	// The route answers a missing or empty resized file with its full-size base after
	// checking only that the base exists, so a zero-length base is a 200
	// (MediaCoverController.cs in Sonarr 4, Sonarr 5 and Radarr).
	if len(data) == 0 {
		return nil, c.decodeFailure(a, resp, errors.New("the answer is empty"))
	}
	out, _ := a.out.(*[]byte) // GetFile, the one attempt with a media type, sets a *[]byte
	*out = data
	return nil, nil
}

// acceptCommand reads an accepted command's answer when a.out is a *CommandAnswer and
// discards it otherwise. The server already took the command, and a caller that sees
// an error may send it again, so no failure here reaches the Result: it zeroes the id
// and is logged once: its kind, or with Config.LogErrText its text, which renders no
// byte the server sent.
func (c *Client) acceptCommand(a *attempt, resp *http.Response, sent Identity, path string) {
	answer, ok := a.out.(*CommandAnswer)
	if !ok {
		discardBody(resp)
		return
	}
	_, readErr, cause := c.readInto(a, resp)
	if readErr != nil {
		cause = c.safeDoError(path, readErr)
	}
	if cause == nil {
		return
	}
	answer.ID = 0
	c.cfg.Log().Warn("arrapi: command accepted; its answer was not read", "app", sent.App,
		"path", path, "error", LogError(cause, c.cfg.LogErrText))
}

// nullListItem finds the first nil item of a top-level list of pointers, GetList's
// shape, which a null item decodes to: no resource list holds one, and GetList's
// mapper would dereference it. out must be a non-nil pointer.
func nullListItem(out any) (index int, found bool) {
	list := reflect.ValueOf(out).Elem()
	if list.Kind() != reflect.Slice || list.Type().Elem().Kind() != reflect.Pointer {
		return 0, false
	}
	for i := range list.Len() {
		if list.Index(i).IsNil() {
			return i, true
		}
	}
	return 0, false
}

// missingID refuses a resource, or an item of a list, whose ID is below 1: a server
// gives every resource one, so a caller would take 0 for a resource there is not.
func missingID(out any) error {
	v := reflect.ValueOf(out).Elem()
	if v.Kind() != reflect.Slice {
		if lacksID(v) {
			return errors.New("the answer has no id of 1 or more")
		}
		return nil
	}
	for i := range v.Len() {
		if lacksID(reflect.Indirect(v.Index(i))) {
			return itemWithoutID(i)
		}
	}
	return nil
}

func itemWithoutID(i int) error { return fmt.Errorf("list item %d has no id of 1 or more", i) }

// lacksID reports whether v is a wire type with an ID, and that is below 1.
func lacksID(v reflect.Value) bool {
	if v.Kind() != reflect.Struct {
		return false
	}
	id := v.FieldByName("ID")
	return id.IsValid() && id.Kind() == reflect.Int && id.Int() < 1
}

// decodeFailure builds the *arrapi.DecodeError of a's accepted answer resp. A cause
// that renders the key is dropped: a hand-set key can equal a declared name, and a type
// that decodes itself can quote the value it refused.
func (c *Client) decodeFailure(a *attempt, resp *http.Response, cause error) error {
	if c.treeRendersKey(cause) {
		cause = nil
	}
	mediaType, _ := mediaTypeOf(resp.Header.Get("Content-Type"))
	return &arrapi.DecodeError{
		Err: cause, Method: a.method, Path: a.shown, ContentType: c.Present(mediaType, ServerTextBytes), Status: resp.StatusCode,
	}
}

// mediaTypeOf is the media type of the Content-Type value ct, its parameters and the
// blanks around it dropped, and whether it is type "/" subtype with each an RFC 9110
// token, ASCII only: mime.ParseMediaType lowercases non-ASCII, so "applİcation/json"
// would read as "application/json".
func mediaTypeOf(ct string) (mt string, ok bool) {
	mt, _, _ = strings.Cut(ct, ";")
	mt = strings.Trim(mt, " \t")
	typ, sub, found := strings.Cut(mt, "/")
	return mt, found && isToken(typ) && isToken(sub)
}

// isToken reports whether s is a non-empty run of RFC 9110 tchar.
func isToken(s string) bool {
	for i := range len(s) {
		b := s[i]
		alnum := 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9'
		if !alnum && !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(b)) {
			return false
		}
	}
	return s != ""
}

// isJSONMediaType matches the Content-Type value ct when its media type is
// application/json or type/subtype+json (RFC 6839) with a subtype name before the
// suffix, folding ASCII case only.
func isJSONMediaType(ct string) bool {
	mt, ok := mediaTypeOf(ct)
	if !ok {
		return false
	}
	if ASCIIEqualFold(mt, "application/json") {
		return true
	}
	const suffix = "+json"
	_, sub, _ := strings.Cut(mt, "/")
	return len(sub) > len(suffix) && ASCIIEqualFold(sub[len(sub)-len(suffix):], suffix)
}

// ASCIIEqualFold compares ASCII-case-insensitively: strings.EqualFold also folds
// non-ASCII runes ("ſonarr" would pass as "Sonarr").
func ASCIIEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
