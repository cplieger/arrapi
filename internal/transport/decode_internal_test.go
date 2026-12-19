package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
)

const decodePath = "/api/v3/history/since"

// decodeProbe has a field of each kind the engines' DTOs decode: time, int, int64,
// bool, a list, a nested object and a token type whose UnmarshalJSON quotes its input.
type decodeProbe struct {
	Date    time.Time   `json:"date"`
	ID      int         `json:"id"`
	Size    int64       `json:"size"`
	HasFile bool        `json:"hasFile"`
	IDs     []int       `json:"ids"`
	Nested  decodeInner `json:"nested"`
	Event   quotingType `json:"eventType"`
}

type decodeInner struct {
	Count int `json:"count"`
}

// quotingType stands for any Unmarshaler whose error renders the value it rejected.
type quotingType int

func (*quotingType) UnmarshalJSON(b []byte) error {
	if b[0] == '{' {
		return fmt.Errorf("bad token %s", b)
	}
	return nil
}

var _ json.Unmarshaler = (*quotingType)(nil)

// decodeBody runs readInto over an accepted 200 GET of decodePath answering body with
// the given Content-Type.
func decodeBody(c *Client, body []byte, contentType string, out any) (cutJSON bool, readErr, err error) {
	a := &attempt{method: http.MethodGet, path: decodePath, shown: decodePath, limit: MaxListBytes, out: out}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
	return c.readInto(a, resp)
}

func decodeErr(t *testing.T, c *Client, body string) error {
	t.Helper()
	var out []decodeProbe
	_, readErr, err := decodeBody(c, []byte(body), "application/json", &out)
	if readErr != nil || err == nil {
		t.Fatalf("readInto(%.80q) = %v, %v; want a decode error", body, readErr, err)
	}
	return err
}

// keyWindow returns the first 8-byte window of key found in s, or "".
func keyWindow(s, key string) string {
	for i := 0; i+8 <= len(key); i++ {
		if strings.Contains(s, key[i:i+8]) {
			return key[i : i+8]
		}
	}
	return ""
}

func randomKey(r *rand.Rand, alphabet string) string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = alphabet[r.IntN(len(alphabet))]
	}
	return string(b)
}

// TestDecodeErrorCarriesNoServerText pins, over random keys echoed into every field
// kind, that a decode error's text does not depend on the value the server sent:
// it holds no 8-byte window of the key, equals the text of the same slot holding
// another value, and wraps at most the decoder's error with its server values
// removed: a copy of the *json.SyntaxError with Offset 0, a rebuilt
// *json.UnmarshalTypeError, or nothing. A key opening with four digits parses as a year, which time.ParseError
// then follows with the rest of the key.
func TestDecodeErrorCarriesNoServerText(t *testing.T) {
	const hex = "0123456789abcdef"
	const digits = "0123456789"
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	slots := []struct {
		name     string
		alphabet string
		body     func(k string) string
		want     string
	}{
		{"date", hex, func(k string) string { return `[{"date":` + q(k) + `}]` }, "a date-time is not RFC 3339"},
		{"int from a string", hex, func(k string) string { return `[{"id":` + q(k) + `}]` }, "field id: a JSON string cannot decode into int"},
		{"int from a number", digits, func(k string) string { return `[{"id":` + k + `}]` }, "field id: a JSON number cannot decode into int"},
		{"int64 from a number", digits, func(k string) string { return `[{"size":` + k + `}]` }, "field size: a JSON number cannot decode into int64"},
		{"bool from a number", digits, func(k string) string { return `[{"hasFile":` + k + `}]` }, "field hasFile: a JSON number cannot decode into bool"},
		{"bool from a string", hex, func(k string) string { return `[{"hasFile":` + q(k) + `}]` }, "field hasFile: a JSON string cannot decode into bool"},
		{"list element", hex, func(k string) string { return `[{"ids":[1,` + q(k) + `]}]` }, "field ids: a JSON string cannot decode into int"},
		{"nested field", hex, func(k string) string { return `[{"nested":{"count":` + q(k) + `}}]` }, "field nested.count: a JSON string cannot decode into int"},
		{"token type", hex, func(k string) string { return `[{"eventType":{"k":` + q(k) + `}}]` }, "the answer does not match the expected shape"},
	}
	r := rand.New(rand.NewPCG(1, 2))
	for _, s := range slots {
		t.Run(s.name, func(t *testing.T) {
			for i := range 200 {
				key := randomKey(r, s.alphabet)
				switch {
				case i%2 == 0:
					key = "2024" + key[4:]
				case key[0] == '0':
					key = "1" + key[1:] // a JSON number has no leading zero
				}
				c := internalClient(t, "unrelated-client-key")
				err := decodeErr(t, c, s.body(key))
				want := "arrapi: decode " + decodePath + ": " + s.want
				for what, text := range map[string]string{"Error()": err.Error(), "%+v": fmt.Sprintf("%+v", err)} {
					if w := keyWindow(text, key); w != "" {
						t.Fatalf("key %s: %s holds %q: %s", key, what, w, text)
					}
					if text != want {
						t.Fatalf("key %s: %s = %q, want %q", key, what, text, want)
					}
				}
				AssertDecodeCause(t, err)
				if cause := errors.Unwrap(err); cause != nil {
					for what, text := range map[string]string{"Err.Error()": cause.Error(), "Err %+v": fmt.Sprintf("%+v", cause)} {
						if w := keyWindow(text, key); w != "" {
							t.Fatalf("key %s: %s holds %q: %s", key, what, w, text)
						}
					}
				}
				if multi, ok := err.(interface{ Unwrap() []error }); ok {
					t.Fatalf("key %s: error wraps %v, want nothing", key, multi.Unwrap())
				}
			}
		})
	}
}

func TestDecodeErrorSyntax(t *testing.T) {
	c := internalClient(t, "unrelated-client-key")
	for _, body := range []string{`{not json`, ``, `[{"id":1}`} {
		err := decodeErr(t, c, body)
		if got, want := err.Error(), "arrapi: decode "+decodePath+": invalid JSON"; got != want {
			t.Errorf("decode(%q) = %q, want %q", body, got, want)
		}
		AssertDecodeCause(t, err)
	}
}

// TestDecodeErrorFieldOnlyFromTheType pins that a field path keeps only names out's
// type declares (declaredNames), never the Go name of a tagged field that is not
// embedded or an unexported field's name: an index or empty segment is dropped, any other segment drops the path.
func TestDecodeErrorFieldOnlyFromTheType(t *testing.T) {
	names := declaredNames(reflect.TypeFor[[]decodeProbe]())
	for field, want := range map[string]string{
		"0.id":                    "id",
		"0.nested.count":          "nested.count",
		"3.ids.12":                "ids",
		"Nested":                  "",
		"wall":                    "",
		"0.date.loc":              "",
		"0.nested.2024abcdef":     "",
		"0.2024abcdef.id":         "",
		"20241234567890123456789": "",
		"":                        "",
	} {
		if got := fieldPath(field, names); got != want {
			t.Errorf("fieldPath(%q) = %q, want %q", field, got, want)
		}
	}
}

type decodeKeyed struct {
	ByName map[string]decodeInner `json:"byName"`
}

// TestDecodeErrorFieldThroughTheDecoder pins the field path the toolchain's decoder
// really reports: it carries list indices and map keys, an empty key included; an
// index or a numeric or empty key is dropped, and any other key the type does not
// declare drops the whole path, from the sentence and from Err. Err's
// Struct is the root type's name, "" for a list (encoding/json v2_inject.go).
func TestDecodeErrorFieldThroughTheDecoder(t *testing.T) {
	c := internalClient(t, "unrelated-client-key")
	const noField = "json: cannot unmarshal string into Go value of type int"
	for body, want := range map[string]struct{ sentence, cause string }{
		`[{"ids":[1,2,"x"]}]`:                     {"field ids: a JSON string cannot decode into int", "json: cannot unmarshal string into Go struct field .ids of type int"},
		`{"byName":{"":{"count":"x"}}}`:           {"field byName.count: a JSON string cannot decode into int", "json: cannot unmarshal string into Go struct field decodeKeyed.byName.count of type int"},
		`{"byName":{"count":{"count":"x"}}}`:      {"field byName.count.count: a JSON string cannot decode into int", "json: cannot unmarshal string into Go struct field decodeKeyed.byName.count.count of type int"},
		`{"byName":{"2024abcdef":{"count":"x"}}}`: {"a JSON string cannot decode into int", noField},
		`{"byName":{"a.b":{"count":"x"}}}`:        {"a JSON string cannot decode into int", noField},
		`{"byName":{"12":{"count":"x"}}}`:         {"field byName.count: a JSON string cannot decode into int", "json: cannot unmarshal string into Go struct field decodeKeyed.byName.count of type int"},
	} {
		var out any = &[]decodeProbe{}
		if body[0] == '{' {
			out = &decodeKeyed{}
		}
		_, readErr, err := decodeBody(c, []byte(body), "application/json", out)
		if readErr != nil || err == nil {
			t.Errorf("readInto(%q) = %v, %v; want a decode error", body, readErr, err)
			continue
		}
		if got := err.Error(); got != "arrapi: decode "+decodePath+": "+want.sentence {
			t.Errorf("decode(%q) = %q, want %q", body, got, "arrapi: decode "+decodePath+": "+want.sentence)
		}
		if cause := errors.Unwrap(err); cause == nil || cause.Error() != want.cause {
			t.Errorf("decode(%q) Err = %v, want %q", body, cause, want.cause)
		}
	}
}

// TestDecodeKeyedMapFills pins the decode the field paths above come out of: a
// well-formed answer fills the map, under the same keys whose bad values the paths
// above name, so each of those paths names a field the decoder really walked.
func TestDecodeKeyedMapFills(t *testing.T) {
	c := internalClient(t, "unrelated-client-key")
	var out decodeKeyed
	body := []byte(`{"byName":{"":{"count":1},"count":{"count":2},"a.b":{"count":3},"2024abcdef":{"count":4},"12":{"count":5}}}`)
	_, readErr, err := decodeBody(c, body, "application/json", &out)
	if readErr != nil || err != nil {
		t.Fatalf("readInto(%q) = %v, %v; want no error", body, readErr, err)
	}
	want := map[string]decodeInner{
		"": {Count: 1}, "count": {Count: 2}, "a.b": {Count: 3},
		"2024abcdef": {Count: 4}, "12": {Count: 5},
	}
	if !maps.Equal(out.ByName, want) {
		t.Errorf("ByName = %v, want %v", out.ByName, want)
	}
}

func TestASCIIEqualFold(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"Sonarr", "Sonarr", true},
		{"SONARR", "Sonarr", true},
		{"sonarr", "Sonarr", true},
		{"\u017fonarr", "Sonarr", false},
		{"Radarr", "Sonarr", false},
		{"Sonar", "Sonarr", false},
		{"Sonarr ", "Sonarr", false},
		{"AZ", "az", true},
		{"az", "AZ", true},
		{"@[", "`{", false},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%q", tc.a), func(t *testing.T) {
			if got := ASCIIEqualFold(tc.a, tc.b); got != tc.want {
				t.Errorf("ASCIIEqualFold(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestIsJSONMediaType(t *testing.T) {
	for mt, want := range map[string]bool{
		"application/json":                true,
		"Application/JSON":                true,
		"application/problem+json":        true,
		"application/PROBLEM+JSON":        true,
		"text/html":                       false,
		"":                                false,
		"application/jsonp":               false,
		"application/json+xml":            false,
		"+json":                           false,
		"application/+json":               false,
		"/problem+json":                   false,
		"application/vnd.a/extra+json":    false,
		"appl\u0130cation/json":           false,
		"appl\u0130cation/problem+json":   false,
		"application/pr\u00f6blem+json":   false,
		"application/json; charset=utf-8": true,
		" application/problem+json ;q=1":  true,
		"application json":                false,
		"application/json/x":              false,
	} {
		if got := isJSONMediaType(mt); got != want {
			t.Errorf("isJSONMediaType(%q) = %v, want %v", mt, got, want)
		}
	}
}

// TestDecodeFailureCutJSON pins that readInto's cut-JSON verdict reads the answer as
// sent; each row first asserts what the presented error shows, its premise.
func TestDecodeFailureCutJSON(t *testing.T) {
	const key = "unrelated-client-key"
	long := "application/vnd." + strings.Repeat("x", ServerTextBytes) + "+json"
	syntax := func(de *arrapi.DecodeError) bool { _, ok := de.Err.(*json.SyntaxError); return ok }
	tests := []struct {
		premise             func(*arrapi.DecodeError) bool
		name, key, ct, body string
		want                bool
	}{
		{
			func(de *arrapi.DecodeError) bool { return de.ContentType == "application/json" && syntax(de) },
			"cut JSON", key, "application/json; charset=utf-8", `{"appName":"Son`, true,
		},
		{
			func(de *arrapi.DecodeError) bool { return !strings.Contains(de.ContentType, "json") && syntax(de) },
			"a key the media type holds", "json", "application/json", `{"appName":"Son`, true,
		},
		{
			func(de *arrapi.DecodeError) bool { return de.ContentType == "application/json" && de.Err == nil },
			"a key the syntax error holds", "end", "application/json", `{"appName":"Son`, true,
		},
		{
			func(de *arrapi.DecodeError) bool {
				return len(de.ContentType) <= ServerTextBytes && !strings.HasSuffix(de.ContentType, "+json") && syntax(de)
			},
			"a media type over the shown cap", key, long, `{"a`, true,
		},
		{
			func(de *arrapi.DecodeError) bool { return de.ContentType == "text/html" && syntax(de) },
			"cut HTML", key, "text/html", `<html><bo`, false,
		},
		{
			func(de *arrapi.DecodeError) bool { _, ok := de.Err.(*json.UnmarshalTypeError); return ok },
			"JSON of another shape", key, "application/json", `[1]`, false,
		},
		{
			func(de *arrapi.DecodeError) bool { return de.ContentType == "application/problem+json" && syntax(de) },
			"cut problem JSON", key, "application/problem+json", `{"title":"Not`, true,
		},
		{
			func(de *arrapi.DecodeError) bool {
				return de.ContentType == "appl\u0130cation/problem+json" && syntax(de)
			},
			"a non-ASCII media type", key, "appl\u0130cation/problem+json", `{"title":"Not`, false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out struct {
				AppName string `json:"appName"`
			}
			cutJSON, readErr, err := decodeBody(internalClient(t, tc.key), []byte(tc.body), tc.ct, &out)
			de, ok := errors.AsType[*arrapi.DecodeError](err)
			if readErr != nil || !ok {
				t.Fatalf("readInto = %v, %v; want a *arrapi.DecodeError", readErr, err)
			}
			if !tc.premise(de) {
				t.Fatalf("the presented error does not show the row's premise: ContentType %q, Err %#v", de.ContentType, de.Err)
			}
			if cutJSON != tc.want {
				t.Errorf("cutJSON = %v, want %v", cutJSON, tc.want)
			}
		})
	}
}
