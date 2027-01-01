package transport

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

// A place is named only where the decoder gave one.
func TestBrokenAtWithoutAPlace(t *testing.T) {
	if got := brokenAt(io.ErrUnexpectedEOF).Error(); strings.Contains(got, "at byte") {
		t.Errorf("brokenAt = %q, want no place", got)
	}
}

type endless struct{ sent int }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	e.sent += len(p)
	return len(p), nil
}

// A row that never ends is given up before twice its cap has come, however much the whole
// answer may hold.
func TestReadRowsGivesUpAnEndlessRow(t *testing.T) {
	title := &endless{}
	a := &attempt{
		path: "/api/v3/series", shown: "/api/v3/series", limit: 8 * MaxObjectBytes, out: new([]*struct{}),
		row: func(int, []byte) error { return nil },
	}
	answer := io.MultiReader(strings.NewReader(`[{"id":1},{"title":"`), title)
	readErr, err := internalClient(t, "test-key").readRows(a, &http.Response{Body: io.NopCloser(answer)})
	e, over := errors.AsType[*arrapi.ResponseTooLargeError](err)
	if readErr != nil || !over || e.Limit != MaxObjectBytes || title.sent > 2*MaxObjectBytes {
		t.Errorf("after %d bytes: %v, %v, want an answer over %d within %d", title.sent, readErr, err, MaxObjectBytes, 2*MaxObjectBytes)
	}
}

func TestReadRowsCapsTheAnswer(t *testing.T) {
	const answer = `[{"id":1},{"id":2},{"id":3}]`
	for limit, whole := range map[int64]bool{int64(len(answer)): true, int64(len(answer)) - 1: false, 20: false} {
		rows := 0
		a := &attempt{path: "/api/v3/series", shown: "/api/v3/series", limit: limit, out: new([]*struct{}), row: func(int, []byte) error {
			rows++
			return nil
		}}
		readErr, err := internalClient(t, "test-key").readRows(a, &http.Response{Body: io.NopCloser(strings.NewReader(answer))})
		if readErr != nil {
			t.Fatalf("limit %d: read error %v", limit, readErr)
		}
		e, over := errors.AsType[*arrapi.ResponseTooLargeError](err)
		if over == whole || over && e.Limit != limit || whole && rows != 3 {
			t.Errorf("limit %d: %d rows, %v, want the whole list %v", limit, rows, err, whole)
		}
	}
}
