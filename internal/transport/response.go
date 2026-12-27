package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/decodehook"
	"github.com/cplieger/arrapi/v4/internal/grabfail"
	"github.com/cplieger/arrapi/v4/internal/statushook"
	"github.com/cplieger/go/httpclient/v2"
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
// a transport outcome. cutJSON reads the media type as sent, since the error's
// ContentType is redacted and cut.
func (c *Client) readInto(a *attempt, resp *http.Response) (cutJSON bool, readErr, err error) {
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
	// encoding/json sets a slice nil on null and leaves a struct as it was, so null
	// would pass as an empty answer; no arr route answers 200 with it (ASP.NET Core
	// answers a null result 204).
	if string(bytes.Trim(data, " \t\r\n")) == "null" {
		return false, nil, c.decodeFailure(a, resp, decodeFault{reason: "the answer is null"})
	}
	out := reflect.TypeOf(a.out)
	if err := json.Unmarshal(data, a.out); err != nil {
		_, syntax := errors.AsType[*json.SyntaxError](err)
		return syntax && isJSONMediaType(resp.Header.Get("Content-Type")), nil, c.decodeFailure(a, resp, newDecodeError(out, err))
	}
	if field, i, found := nullItem(data, out); found {
		return false, nil, c.decodeFailure(a, resp, nullItemFault(field, i))
	}
	if i, found := nullListItem(a.out); found {
		return false, nil, c.decodeFailure(a, resp, decodeFault{reason: listItem(i) + " is null"})
	}
	if fault, found := missingID(a.out); found {
		return false, nil, c.decodeFailure(a, resp, fault)
	}
	return false, nil, nil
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
		return nil, c.decodeFailure(a, resp, decodeFault{reason: "the answer is not " + a.media})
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
		return nil, c.decodeFailure(a, resp, decodeFault{reason: "the answer is empty"})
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
	c.cfg.Logger.Warn("arrapi: command accepted; its answer was not read", "app", sent.App,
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

func nullItemFault(field string, i int) decodeFault {
	return decodeFault{field: field, reason: "item " + strconv.Itoa(i) + " is null"}
}

func listItem(i int) string { return "list item " + strconv.Itoa(i) }

// missingID finds a resource of a decoded answer, or of its list, whose ID is below 1: a
// server gives every resource one, so a caller would take 0 for a resource there is not.
func missingID(out any) (f decodeFault, found bool) {
	v := reflect.ValueOf(out).Elem()
	if v.Kind() != reflect.Slice {
		return decodeFault{reason: "the answer has no id of 1 or more"}, lacksID(v)
	}
	for i := range v.Len() {
		if lacksID(reflect.Indirect(v.Index(i))) {
			return decodeFault{reason: listItem(i) + " has no id of 1 or more"}, true
		}
	}
	return decodeFault{}, false
}

// lacksID reports whether v is a wire type with an ID, and that is below 1.
func lacksID(v reflect.Value) bool {
	if v.Kind() != reflect.Struct {
		return false
	}
	id := v.FieldByName("ID")
	return id.IsValid() && id.Kind() == reflect.Int && id.Int() < 1
}

// decodeFault is what one decode site found: arrapi's sentence, the declared field it
// names, and the decoder's error already scrubbed by newDecodeError (nil when none).
type decodeFault struct {
	cause         error
	field, reason string
}

// decodeFailure builds the *arrapi.DecodeError of a's accepted answer resp. A cause
// whose text still renders the key is dropped: a hand-set key can be short enough to
// sit in a syntax error's fragment, or equal a declared name.
func (c *Client) decodeFailure(a *attempt, resp *http.Response, f decodeFault) error {
	mediaType, _ := mediaTypeOf(resp.Header.Get("Content-Type"))
	cause := f.cause
	if c.treeRendersKey(cause) {
		cause = nil
	}
	return decodehook.New(decodehook.Fields{
		Err:         cause,
		Method:      a.method,
		Path:        a.shown,
		ContentType: c.Present(mediaType, ServerTextBytes),
		Field:       f.field,
		Reason:      f.reason,
		Status:      resp.StatusCode,
	})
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

// newDecodeError keeps of the decoder's err only the causes DecodeError.Unwrap names: a
// decoder's error can quote any part of the value it rejected, a server can echo the
// key there, and the answer's bytes or a field type choose Offset.
func newDecodeError(out reflect.Type, err error) decodeFault {
	if se, ok := errors.AsType[*json.SyntaxError](err); ok {
		safe := *se
		safe.Offset = 0
		return decodeFault{cause: &safe, reason: "invalid JSON"}
	}
	if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		field, kind, typ := fieldPath(te.Field, declaredNames(out)), jsonKind(te.Value), answerType(out, te.Type)
		cause := &json.UnmarshalTypeError{Value: kind, Type: typ}
		if field != "" {
			// A Struct with no Field renders as "Go struct field T. of type".
			cause.Struct, cause.Field = rootTypeName(out, te.Struct), field
		}
		return decodeFault{
			cause:  cause,
			field:  field,
			reason: "a JSON " + kind + " cannot decode into " + typ.String(),
		}
	}
	if _, ok := errors.AsType[*time.ParseError](err); ok {
		return decodeFault{reason: "a date-time is not RFC 3339"}
	}
	return decodeFault{reason: "the answer does not match the expected shape"}
}

// answerType returns want when it is identical to a type out reaches, and out's
// element type otherwise. reflect.Type is an interface, so a field type can satisfy it
// with a String of the answer's own bytes, or build a real type with reflect.StructOf
// out of an identifier taken from them; only identity with a declared type establishes
// that the name is not the answer's. The replacement is never nil, because
// UnmarshalTypeError's Error dereferences Type.
func answerType(out, want reflect.Type) reflect.Type {
	if want != nil && reaches(out, want, map[reflect.Type]bool{}) {
		return want
	}
	for out.Kind() == reflect.Pointer {
		out = out.Elem()
	}
	return out
}

// refusalTyper is a wire field type whose UnmarshalJSON refuses a value with a
// *json.UnmarshalTypeError naming RefusalType, a type the decode target does not hold.
type refusalTyper interface{ RefusalType() reflect.Type }

// reaches reports whether want is t, the type *t's RefusalType names, or a type the
// decoder walks into from t: a pointer, slice or array element, a map key or element,
// or an exported or embedded field. seen bounds a type that holds itself.
func reaches(t, want reflect.Type, seen map[reflect.Type]bool) bool {
	if t == want {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	if typer, ok := reflect.TypeAssert[refusalTyper](reflect.New(t)); ok && typer.RefusalType() == want {
		return true
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return reaches(t.Elem(), want, seen)
	case reflect.Map:
		return reaches(t.Key(), want, seen) || reaches(t.Elem(), want, seen)
	case reflect.Struct:
		for _, f := range reflect.VisibleFields(t) {
			if (f.IsExported() || f.Anonymous) && reaches(f.Type, want, seen) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// rootTypeName returns name when it names out's element type, the type encoding/json
// names in Struct, and "" otherwise.
func rootTypeName(out reflect.Type, name string) string {
	for out.Kind() == reflect.Pointer {
		out = out.Elem()
	}
	if name == out.Name() {
		return name
	}
	return ""
}

// jsonKind keeps only the kind word of UnmarshalTypeError.Value, which can go on to
// quote the literal ("number 2024...").
func jsonKind(value string) string {
	kind, _, _ := strings.Cut(value, " ")
	switch kind {
	case "string", "number", "bool", "array", "object":
		return kind
	}
	return "value"
}

// fieldPath renders an UnmarshalTypeError.Field only from names out's type declares.
// Go's default encoding/json is built on json/v2 (internal/buildcfg/exp.go JSONv2),
// whose Field is the input's JSON Pointer with "/" as "." (v2_inject.go), so list
// indices and map keys, an empty key included, reach it: an index or empty segment is
// dropped and any segment the type does not declare drops the path.
func fieldPath(field string, names map[string]bool) string {
	var kept []string
	for seg := range strings.SplitSeq(field, ".") {
		if seg == "" || strings.Trim(seg, "0123456789") == "" {
			continue
		}
		if !names[seg] {
			return ""
		}
		kept = append(kept, seg)
	}
	return strings.Join(kept, ".")
}

// declaredNames is every JSON field name, and every embedded field's Go name, of the
// struct types reachable from t, over the fields encoding/json decodes (exported or
// embedded).
func declaredNames(t reflect.Type) map[string]bool {
	names := map[string]bool{}
	addNames(t, names, map[reflect.Type]bool{})
	return names
}

func addNames(t reflect.Type, names map[string]bool, seen map[reflect.Type]bool) {
	for t != nil && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map) {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	for f := range t.Fields() {
		name, ok := jsonName(&f)
		if !ok {
			continue
		}
		names[name] = true
		if f.Anonymous {
			names[f.Name] = true
		}
		addNames(f.Type, names, seen)
	}
}

// jsonName is f's JSON name (its Go name when untagged), and false for a field
// encoding/json skips.
func jsonName(f *reflect.StructField) (string, bool) {
	if !f.IsExported() && !f.Anonymous {
		return "", false
	}
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	switch name {
	case "-":
		return "", false
	case "":
		return f.Name, true
	}
	return name, true
}
