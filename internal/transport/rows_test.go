package transport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

// TestGetLibraryAnswersAsGetListDoes: the way an answer is read changes neither the
// items nor the error a caller gets.
func TestGetLibraryAnswersAsGetListDoes(t *testing.T) {
	type list func(context.Context, *transport.Client, *transport.Detection, string, func(*wireNested) wireNested) ([]wireNested, transport.Result)
	for _, body := range []string{
		`[]`, ` [ {"id":3} , {"id":1} ] `, `[{"id":1,"seasons":[{"number":1}],"tags":[2]}]`,
		`null`, `{}`, `{"message":"no"}`, `"x"`, `5`, `true`, ``, `<html>`, `not found`, `try again`, `"cut`, `[1]`, `[[]]`,
		`[`, `[{"id":1}`, `[{"id":1},`, `[{"id":1},]`, `[{"id":1}{"id":2}]`, `[{"id":1}] x`, `[{"id":1}] []`,
		`[null]`, `[{"id":1}, null]`, `[{"id":1,"tags":[4,null]}]`, `[{"id":1},{"id":2,"seasons":[null]}]`,
		`[{"id":"1"}]`, `[{"id":1,"tags":{}}]`, `[{"id":1,"title":"\q"}]`,
		`[{"id":1,"id":2}]`, "[{\"id\":1,\"title\":\"\xff\"}]",
		`[{}]`, `[{"id":1},{"id":0}]`, `[{"id":1},{"id":2},{"id":-3}]`,
	} {
		t.Run(body, func(t *testing.T) {
			read := func(get list) ([]wireNested, transport.Result) {
				f := newFake(t, nil)
				c := newClient(t, f.srv.URL, transport.Config{})
				d := detect(t, c, f, v4)
				f.set(reply(200, v4, body))
				return get(t.Context(), c, d, "/api/v3/series?x=1", func(w *wireNested) wireNested { return *w })
			}
			want, wantRes := read(transport.GetList[wireNested, wireNested])
			got, res := read(transport.GetLibrary[wireNested, wireNested])
			if !reflect.DeepEqual(got, want) {
				t.Errorf("GetLibrary = %#v, want %#v", got, want)
			}
			if (res.Err == nil) != (wantRes.Err == nil) || res.Verdict != wantRes.Verdict || res.Next != wantRes.Next {
				t.Fatalf("GetLibrary = (%v, %v, %v), want (%v, %v, %v)", res.Err, res.Verdict, res.Next, wantRes.Err, wantRes.Verdict, wantRes.Next)
			}
			if res.Err == nil {
				return
			}
			kind, wantKind := transport.DecodeKind(t, res.Err), transport.DecodeKind(t, wantRes.Err)
			if kind != wantKind || kind == "" && res.Err.Error() != wantRes.Err.Error() {
				t.Errorf("GetLibrary's error is %q (%v), want %q (%v)", kind, res.Err, wantKind, wantRes.Err)
			}
		})
	}
}

// A library over the cap of the other lists is read; a row over the cap of one resource
// is not.
func TestGetLibraryCapsEachRow(t *testing.T) {
	read := func(t *testing.T, rows, size int) (int, transport.Result) {
		f := newFake(t, nil)
		c := newClient(t, f.srv.URL, transport.Config{})
		d := detect(t, c, f, v4)
		row := `{"id":1,"title":"` + strings.Repeat("x", size) + `"}`
		f.set(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Application-Version", v4)
			sep := "["
			for range rows {
				if _, err := io.WriteString(w, sep+row); err != nil {
					return
				}
				sep = ","
			}
			_, _ = io.WriteString(w, "]")
		})
		got, res := transport.GetLibrary(t.Context(), c, d, "/api/v3/series", itemID)
		return len(got), res
	}
	t.Run("blanks behind the list", func(t *testing.T) {
		f := newFake(t, nil)
		c := newClient(t, f.srv.URL, transport.Config{})
		d := detect(t, c, f, v4)
		f.set(reply(200, v4, `[{"id":1}]`+strings.Repeat(" ", 3*transport.MaxObjectBytes)))
		if got, res := transport.GetLibrary(t.Context(), c, d, "/api/v3/series", itemID); len(got) != 1 || res.Err != nil {
			t.Errorf("GetLibrary = (%v, %v), want the one row", got, res.Err)
		}
	})
	t.Run("a list over 64 MiB", func(t *testing.T) {
		if n, res := read(t, 80, 900<<10); n != 80 || res.Err != nil {
			t.Errorf("GetLibrary = (%d rows, %v), want 80", n, res.Err)
		}
	})
	const empty = len(`{"id":1,"title":""}`)
	t.Run("rows of 1 MiB", func(t *testing.T) {
		if n, res := read(t, 3, transport.MaxObjectBytes-empty); n != 3 || res.Err != nil {
			t.Errorf("GetLibrary = (%d rows, %v), want 3", n, res.Err)
		}
	})
	for name, over := range map[string]int{"a byte": 1, "a MiB": transport.MaxObjectBytes, "4 MiB": 4 * transport.MaxObjectBytes} {
		t.Run("a row over 1 MiB by "+name, func(t *testing.T) {
			n, res := read(t, 3, transport.MaxObjectBytes-empty+over)
			e, ok := errors.AsType[*arrapi.ResponseTooLargeError](res.Err)
			if !ok || e.Limit != transport.MaxObjectBytes || n != 0 || res.Next != transport.NextDone {
				t.Errorf("GetLibrary = (%d rows, %v, next %v), want a *ResponseTooLargeError at %d", n, res.Err, res.Next, transport.MaxObjectBytes)
			}
		})
	}
}

func TestGetLibraryCutByTheConnectionIsRetried(t *testing.T) {
	f := newFake(t, nil)
	c := newClient(t, f.srv.URL, transport.Config{})
	d := detect(t, c, f, v4)
	f.set(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Application-Version", v4)
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `[{"id":1},{"id":2}`)
	})
	got, res := transport.GetLibrary(t.Context(), c, d, "/api/v3/series", itemID)
	if got != nil || res.Verdict != transport.VerdictTransport || res.Next != transport.NextRetry {
		t.Errorf("GetLibrary = (%v, %v, %v, %v), want no rows and a transport failure to retry", got, res.Err, res.Verdict, res.Next)
	}
}
