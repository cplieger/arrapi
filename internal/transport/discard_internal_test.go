package transport

import (
	"net/http"
	"strings"
	"testing"
)

type readCounter struct {
	r      *strings.Reader
	read   int
	closed bool
}

func (b *readCounter) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read += n
	return n, err
}

func (b *readCounter) Close() error { b.closed = true; return nil }

// A body of unknown length or declared at most maxDiscardBytes is drained up to that
// bound, so its connection can be reused; a longer one is closed unread.
func TestDiscardBody(t *testing.T) {
	for _, tc := range []struct {
		length int64
		size   int
		read   int
	}{
		{-1, 10, 10},
		{-1, maxDiscardBytes + 10, maxDiscardBytes},
		{maxDiscardBytes, maxDiscardBytes, maxDiscardBytes},
		{maxDiscardBytes + 1, maxDiscardBytes + 1, 0},
	} {
		body := &readCounter{r: strings.NewReader(strings.Repeat("x", tc.size))}
		discardBody(&http.Response{ContentLength: tc.length, Body: body})
		if body.read != tc.read || !body.closed {
			t.Errorf("length %d: read %d bytes, closed %v; want %d, closed", tc.length, body.read, body.closed, tc.read)
		}
	}
}
