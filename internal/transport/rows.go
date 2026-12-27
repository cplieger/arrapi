package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"

	"github.com/cplieger/arrapi/v4"
)

// readRows reads a list answer row by row and gives each row's JSON to a.row, so the
// whole answer is never in memory. A row holds at most MaxObjectBytes, as the same
// resource read by its id does, and the answer at most a.limit; a longer row is refused
// before the reader has taken twice that.
func (c *Client) readRows(a *attempt, resp *http.Response) (readErr, err error) {
	defer resp.Body.Close()
	body := &rowReader{r: resp.Body, limit: a.limit, left: a.limit + 1, row: 2 * MaxObjectBytes}
	fault, bad := scanRows(json.NewDecoder(body), body, a)
	switch {
	case body.over != 0:
		return nil, &arrapi.ResponseTooLargeError{Path: a.shown, Limit: body.over}
	case body.err != nil:
		return body.err, nil
	case bad:
		return nil, c.decodeFailure(a, resp, fault)
	}
	return nil, nil
}

// scanRows gives a.row each row of the list dec reads. body's own failure can end the
// scan as a fault, so its caller judges body first.
func scanRows(dec *json.Decoder, body *rowReader, a *attempt) (f decodeFault, bad bool) {
	list := reflect.TypeOf(a.out)
	first, err := dec.Token()
	if err != nil {
		return newDecodeError(list, cutAsSyntax(err)), true
	}
	if first != json.Delim('[') {
		return notAList(a.out, first), true
	}
	for i := 0; ; i++ {
		body.row = 2 * MaxObjectBytes
		if !dec.More() {
			break
		}
		var row json.RawMessage
		if err := dec.Decode(&row); err != nil {
			return newDecodeError(list, cutAsSyntax(err)), true
		}
		if len(row) > MaxObjectBytes {
			body.over = MaxObjectBytes
			return f, true
		}
		if f, bad := a.row(i, row); bad {
			return f, true
		}
	}
	if _, err := dec.Token(); err != nil {
		return newDecodeError(list, cutAsSyntax(err)), true
	}
	body.row = body.left + 1 // no row: only blanks can follow
	switch _, err := dec.Token(); {
	case err == nil:
		return newDecodeError(list, json.Unmarshal([]byte("[] []"), new(any))), true
	case !errors.Is(err, io.EOF):
		return newDecodeError(list, err), true
	}
	return decodeFault{}, false
}

// cutAsSyntax is err, or json.Unmarshal's error for the same cut answer where the
// decoder reports the end of its input.
func cutAsSyntax(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return json.Unmarshal([]byte("["), new(any))
	}
	return err
}

// notAList is the fault of an answer that starts with first in place of a list.
func notAList(out any, first json.Token) decodeFault {
	if first == nil {
		return decodeFault{reason: "the answer is null"}
	}
	value := []byte("{}")
	if _, object := first.(json.Delim); !object {
		value, _ = json.Marshal(first)
	}
	return newDecodeError(reflect.TypeOf(out), json.Unmarshal(value, out))
}

// decodeRow decodes row i of a list into w, a pointer to its wire type.
func decodeRow(i int, row []byte, w any) (f decodeFault, bad bool) {
	if string(row) == "null" {
		return decodeFault{reason: listItem(i) + " is null"}, true
	}
	if err := json.Unmarshal(row, w); err != nil {
		return newDecodeError(reflect.TypeOf(w), err), true
	}
	if field, at, found := nullItem(row, reflect.TypeOf(w)); found {
		return nullItemFault(field, at), true
	}
	if lacksID(reflect.ValueOf(w).Elem()) {
		return decodeFault{reason: listItem(i) + " has no id of 1 or more"}, true
	}
	return decodeFault{}, false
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
