package transport

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/jsonx/v2"
)

// readRows reads a list answer row by row and gives each row's JSON to a.row, so the
// whole answer is never in memory. A row holds at most MaxObjectBytes, as the same
// resource read by its id does, and the answer at most a.limit; a longer row is refused
// before the reader has taken twice that.
func (c *Client) readRows(a *attempt, resp *http.Response) (readErr, err error) {
	defer resp.Body.Close()
	body := &rowReader{r: resp.Body, limit: a.limit, left: a.limit + 1, row: 2 * MaxObjectBytes}
	// decodeRow judges the names and the text of a row.
	dec := jsontext.NewDecoder(body, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	fault := scanRows(dec, body, a)
	switch {
	case body.over != 0:
		return nil, &arrapi.ResponseTooLargeError{Path: a.shown, Limit: body.over}
	case body.err != nil:
		return body.err, nil
	case fault != nil:
		return nil, c.decodeFailure(a, resp, fault)
	}
	return nil, nil
}

// scanRows gives a.row each row of the list dec reads. body's own failure can end the
// scan as a fault, so its caller judges body first.
func scanRows(dec *jsontext.Decoder, body *rowReader, a *attempt) error {
	switch kind := dec.PeekKind(); kind {
	case '[':
	case 'n':
		return errNullAnswer
	case jsontext.KindInvalid:
		_, err := dec.ReadToken()
		return brokenAt(err)
	default:
		got := map[jsontext.Kind]string{'{': "object", '"': "string", '0': "number", 't': "boolean", 'f': "boolean"}[kind]
		return &jsonx.Error{Kind: jsonx.WrongType, Want: "array", Got: got, Offset: -1}
	}
	if _, err := dec.ReadToken(); err != nil {
		return brokenAt(err)
	}
	for i := 0; ; i++ {
		body.row = 2 * MaxObjectBytes
		if dec.PeekKind() == ']' {
			break
		}
		row, err := dec.ReadValue()
		if err != nil {
			return brokenAt(err)
		}
		if len(row) > MaxObjectBytes {
			body.over = MaxObjectBytes
			return nil
		}
		if err := a.row(i, row); err != nil {
			return err
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return brokenAt(err)
	}
	body.row = body.left + 1 // no row: only blanks can follow
	end := dec.InputOffset()
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return &jsonx.Error{Kind: jsonx.TrailingData, Offset: end}
	}
	return nil
}

// brokenAt is the fault of a list whose text dec refused with err.
func brokenAt(err error) error {
	e := &jsonx.Error{Kind: jsonx.Malformed, Offset: -1}
	if at, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		e.Offset = at.ByteOffset
	}
	return e
}

// decodeRow decodes row i of a list into w, a pointer to its wire type.
func decodeRow(i int, row []byte, w any) error {
	if string(row) == "null" {
		return fmt.Errorf("list item %d is null", i)
	}
	if err := decodeJSON(row, w); err != nil {
		return fmt.Errorf("list item %d: %w", i, err)
	}
	if lacksID(reflect.ValueOf(w).Elem()) {
		return itemWithoutID(i)
	}
	return nil
}

// rowReader reads r within the bytes left for the current row and for the answer.
type rowReader struct {
	r     io.Reader
	err   error // r's own failure
	limit int64 // the answer's cap
	left  int64 // bytes to read before the answer is over its cap
	row   int64 // bytes to read before the row is
	over  int64 // the cap that ended the reading, or 0
}

func (b *rowReader) Read(p []byte) (int, error) {
	switch {
	case b.row <= 0:
		b.over = MaxObjectBytes
		return 0, io.ErrUnexpectedEOF
	case b.left <= 0:
		b.over = b.limit
		return 0, io.ErrUnexpectedEOF
	}
	n, err := b.r.Read(p[:min(int64(len(p)), b.row, b.left)])
	b.row -= int64(n)
	b.left -= int64(n)
	if err != nil && err != io.EOF { //nolint:errorlint // io.Reader returns io.EOF itself; anything else is a failed read
		b.err = err
	}
	return n, err
}
