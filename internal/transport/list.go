package transport

import (
	"context"
	"net/http"
)

// Accepted reports whether r is an accepted answer that decoded: the one rule a read's
// value, and a by-id read's found flag, rest on.
func (r Result) Accepted() bool { return r.Verdict == VerdictAccept && r.Err == nil }

// GetList reads the list at path in one attempt and maps every item; on any result
// but Accepted it returns no items. A null item is a decode error (nullListItem).
func GetList[W, T any](ctx context.Context, c *Client, d *Detection, path string, m func(*W) T) ([]T, Result) {
	var wire []*W
	r := c.GetJSON(ctx, d, path, MaxListBytes, &wire)
	return mapList(r, wire, m)
}

// GetLibrary is GetList for the list of every series or movie, which can be far over
// MaxListBytes: it is read row by row (readRows), so only its rows as T stay in memory.
func GetLibrary[W, T any](ctx context.Context, c *Client, d *Detection, path string, m func(*W) T) ([]T, Result) {
	out := []T{}
	_, r := c.send(ctx, &attempt{
		call: CallRead, det: d, path: path, shown: stripQuery(path), method: http.MethodGet, limit: maxLibraryBytes, out: new([]*W),
		row: func(i int, row []byte) (decodeFault, bool) {
			w := new(W)
			f, bad := decodeRow(i, row, w)
			if !bad {
				out = append(out, m(w))
			}
			return f, bad
		},
	})
	if !r.Accepted() {
		return nil, r
	}
	return out, r
}

// GetListOnce is GetList over GetOnce: the list is requested at most once.
func GetListOnce[W, T any](ctx context.Context, c *Client, d *Detection, path string, m func(*W) T) ([]T, Result) {
	var wire []*W
	r := c.GetOnce(ctx, d, path, MaxListBytes, &wire)
	return mapList(r, wire, m)
}

func mapList[W, T any](r Result, wire []*W, m func(*W) T) ([]T, Result) {
	if !r.Accepted() {
		return nil, r
	}
	out := make([]T, len(wire))
	for i, w := range wire {
		out[i] = m(w)
	}
	return out, r
}

// GetOne reads one resource by id in one attempt and maps it; absence is r's
// VerdictAbsent, and on any result but Accepted it returns the zero value.
func GetOne[W, T any](ctx context.Context, c *Client, d *Detection, path string, m func(*W) T) (T, Result) {
	var w W
	r := c.GetByID(ctx, d, path, &w)
	if !r.Accepted() {
		var zero T
		return zero, r
	}
	return m(&w), r
}
