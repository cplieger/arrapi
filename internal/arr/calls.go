package arr

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/outbound/rest"
)

// List reads a list and turns each row into a T.
func List[W, T any](ctx context.Context, t Talk, r rest.Request, read func(*W) (T, Flaw)) ([]T, error) {
	var rows *Rows[W]
	if err := t.do(ctx, &r, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, t.unusable(r, Flaw{Text: "it is null and no list"})
	}
	out := make([]T, 0, len(*rows))
	for i := range *rows {
		v, flaw := read(&(*rows)[i])
		if flaw != (Flaw{}) {
			return nil, t.unusable(r, Flaw{"/[]/" + flaw.Field, flaw.Text})
		}
		out = append(out, v)
	}
	return out, nil
}

// One reads the thing with id. It is false only if the server says it has none.
func One[W, T any](ctx context.Context, t Talk, route string, id int, read func(*W) (T, Flaw), idOf func(*W) int) (v T, found bool, err error) {
	var none T
	r := rest.Request{Route: route + "/{id}", Path: []string{strconv.Itoa(id)}}
	var row *W
	if err = t.do(ctx, &r, &row); err != nil {
		if t.gone(ctx, err) {
			return none, false, nil
		}
		return none, false, err
	}
	if row == nil || idOf(row) != id {
		return none, false, t.unusable(r, Flaw{"/id", "it is not the one asked for"})
	}
	v, flaw := read(row)
	if flaw != (Flaw{}) {
		return none, false, t.unusable(r, Flaw{"/" + flaw.Field, flaw.Text})
	}
	return v, true, nil
}

// Tags reads every tag.
func Tags(ctx context.Context, t Talk) ([]arrapi.Tag, error) {
	return List(ctx, t, rest.Request{Route: "/tag"}, func(w *TagRow) (arrapi.Tag, Flaw) {
		if w.ID < 1 {
			return arrapi.Tag{}, Missing("id")
		}
		return arrapi.Tag{ID: w.ID, Label: w.Label}, Flaw{}
	})
}

// RootFolders reads the path of every root folder.
func RootFolders(ctx context.Context, t Talk) ([]string, error) {
	return List(ctx, t, rest.Request{Route: "/rootfolder"}, func(w *RootFolderRow) (string, Flaw) {
		if w.Path == "" {
			return "", Missing("path")
		}
		return w.Path, Flaw{}
	})
}

// Since is the request for the history from since on.
func Since(since time.Time) rest.Request {
	return rest.Request{Route: "/history/since", Query: url.Values{"date": {since.UTC().Format(time.RFC3339)}}}
}

// Keep leaves the records whose event is one of events, all of them if there are none.
func Keep[R any, E comparable](records []R, err error, eventOf func(*R) E, events []E) ([]R, error) {
	if err != nil || len(events) == 0 {
		return records, err
	}
	var unknown E
	return slices.DeleteFunc(records, func(r R) bool {
		e := eventOf(&r)
		return e == unknown || !slices.Contains(events, e)
	}), nil
}

// Poster reads the poster of the series or movie with id. It is false only if the
// server says it has none.
func Poster(ctx context.Context, t Talk, id int) (arrapi.Cover, bool, error) {
	r := rest.Request{Route: "/mediacover/{id}/poster.jpg", Path: []string{strconv.Itoa(id)}}
	var data []byte
	if err := t.do(ctx, &r, &data); err != nil {
		if t.gone(ctx, err) {
			return arrapi.Cover{}, false, nil
		}
		return arrapi.Cover{}, false, err
	}
	kind := http.DetectContentType(data)
	if !strings.HasPrefix(kind, "image/") {
		return arrapi.Cover{}, false, t.unusable(r, Flaw{Text: "it is no picture; is the address right?"})
	}
	return arrapi.Cover{ContentType: kind, Data: data}, true, nil
}

// Rescan sends command for the series or movie with id, once.
func Rescan(ctx context.Context, s *Server, command, member string, id int) error {
	if err := CheckID(strings.TrimSuffix(member, "Id")+" id", id); err != nil {
		return err
	}
	t := s.Ask(ctx)
	r := rest.Request{Method: http.MethodPost, Route: "/command", Body: map[string]any{"name": command, member: id}}
	var w *CommandAnswer
	if err := t.do(ctx, &r, &w); err != nil {
		return err
	}
	if w == nil || w.ID < 1 {
		return t.unusable(r, Missing("/id"))
	}
	return nil
}

// Grab asks the server to grab a release of its last search, once.
func Grab(ctx context.Context, s *Server, guid string, indexerID int) error {
	if guid == "" {
		return Refuse("the release's GUID", "is empty")
	}
	if err := CheckID("indexer id", indexerID); err != nil {
		return err
	}
	t := s.AskAfresh(ctx)
	r := rest.Request{Method: http.MethodPost, Route: "/release", Body: GrabRow{GUID: guid, IndexerID: indexerID}}
	var w *GrabRow
	if err := t.do(ctx, &r, &w); err != nil {
		if refused(err) {
			return &arrapi.GrabError{Reason: grabReason(err), Err: err}
		}
		return err
	}
	if w == nil || w.GUID != guid || w.IndexerID != indexerID {
		return t.unusable(r, Flaw{"/guid", "it is not the release asked for"})
	}
	return nil
}

// refused reports whether err says that nothing was done: a 4xx, which both servers
// write before they hand a release to a download client, or a redirect, which neither
// writes for a request it carries out. A 408 and every 5xx can come from a proxy, or
// from a server that failed after the grab.
func refused(err error) bool {
	code := statusOf(err)
	return code/100 == 3 || code/100 == 4 && code != http.StatusRequestTimeout
}

// grabReason reads the sentences the ReleaseController of both servers writes, in
// every version the same. Each is cut before its apostrophe, which their JSON escapes.
func grabReason(err error) arrapi.GrabReason {
	e, ok := errors.AsType[*rest.RefusedError](err)
	for _, known := range []struct {
		sentence string
		code     int
		reason   arrapi.GrabReason
	}{
		{"find requested release in cache", http.StatusNotFound, arrapi.GrabNotCached},
		{"will need to be manually provided", http.StatusNotFound, arrapi.GrabUnmapped},
		{"Getting release from indexer failed", http.StatusConflict, arrapi.GrabUnavailable},
	} {
		if ok && statusOf(err) == known.code && bytes.Contains(e.Said(), []byte(known.sentence)) {
			return known.reason
		}
	}
	return 0
}

// Page is the page of a series or movie in the server's own web interface under base,
// "" if base or name is empty or base cannot be read. A user and password in base
// are dropped.
func Page(base, kind, name string) string {
	u, err := url.Parse(base)
	if err != nil || base == "" || name == "" {
		return ""
	}
	u.User = nil
	name = url.PathEscape(name)
	if name == "." || name == ".." {
		name = strings.ReplaceAll(name, ".", "%2E") // a browser would leave the folder
	}
	return strings.TrimRight(u.String(), "/") + "/" + kind + "/" + name
}
