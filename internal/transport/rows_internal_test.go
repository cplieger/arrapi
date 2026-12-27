package transport

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestReadRowsCapsTheAnswer(t *testing.T) {
	const answer = `[{"id":1},{"id":2},{"id":3}]`
	for limit, whole := range map[int64]bool{int64(len(answer)): true, int64(len(answer)) - 1: false, 20: false} {
		rows := 0
		a := &attempt{path: "/api/v3/series", shown: "/api/v3/series", limit: limit, out: new([]*struct{}), row: func(int, []byte) (decodeFault, bool) {
			rows++
			return decodeFault{}, false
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
