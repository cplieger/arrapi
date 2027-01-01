package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/jsonx"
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

	ByName map[string]decodeInner `json:"byName"`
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
func decodeBody(c *Client, body []byte, contentType string, out any) (broken bool, readErr, err error) {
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

// The bytes are counted from the answer's first.
func TestDecodeErrorSaysWhatAndWhere(t *testing.T) {
	c := internalClient(t, "unrelated-client-key")
	for body, want := range map[string]string{
		`[{"date":"2024abcdef"}]`:                   "wrong type at byte 9 in [0].date",
		`[{"id":1},{"id":"2024abcdef"}]`:            "wrong type at byte 16 in [1].id: want number, got string",
		`[{"id":99999999999999999999}]`:             "wrong type at byte 7 in [0].id",
		`[{"hasFile":2024}]`:                        "wrong type at byte 12 in [0].hasFile: want boolean, got number",
		`[{"ids":[1,"2024abcdef"]}]`:                "wrong type at byte 11 in [0].ids[1]: want number, got string",
		`[{"ids":[1,null]}]`:                        "null item at byte 11 in [0].ids[1]",
		`[{"nested":{"count":"2024abcdef"}}]`:       "wrong type at byte 20 in [0].nested.count: want number, got string",
		`[{"eventType":{"k":"2024abcdef"}}]`:        "wrong type at byte 14 in [0].eventType",
		`[{"byName":{"2024abcdef":{"count":"x"}}}]`: "wrong type at byte 34 in [0].byName[*].count: want number, got string",
		`[{"id":1,"id":2}]`:                         "duplicate name at byte 9 in [0].id",
		`[{"id":1}`:                                 "malformed at byte 9",
		`[{"id":1}] x`:                              "trailing data at byte 11",
		`{not json`:                                 "malformed at byte 2",
		``:                                          "malformed at byte 0",
		`null`:                                      "the answer is null",
		`[null]`:                                    "null item at byte 1 in [0]",
		`[{"id":0}]`:                                "list item 0 has no id of 1 or more",
	} {
		if got := decodeErr(t, c, body).Error(); got != "arrapi: decode "+decodePath+": "+want {
			t.Errorf("decode(%q) = %q, want %q", body, got, want)
		}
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
		"azAZ09/azAZ09+json":              true,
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

// TestDecodeFailureOfBrokenJSON pins that readInto's broken verdict reads the answer as
// sent; each row first asserts what the presented error shows, its premise.
func TestDecodeFailureOfBrokenJSON(t *testing.T) {
	const key = "unrelated-client-key"
	long := "application/vnd." + strings.Repeat("x", ServerTextBytes) + "+json"
	kind := func(de *arrapi.DecodeError) jsonx.Kind {
		e, _ := errors.AsType[*jsonx.Error](de)
		if e == nil {
			return ""
		}
		return e.Kind
	}
	syntax := func(de *arrapi.DecodeError) bool { return kind(de) == jsonx.Malformed }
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
			func(de *arrapi.DecodeError) bool { return !strings.Contains(de.ContentType, "json") && de.Err == nil },
			"a key the media type holds", "json", "application/json", `{"appName":"Son`, true,
		},
		{
			func(de *arrapi.DecodeError) bool { return de.ContentType == "application/json" && de.Err == nil },
			"a key the error's text holds", "malformed", "application/json", `{"appName":"Son`, true,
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
			func(de *arrapi.DecodeError) bool { return kind(de) == jsonx.WrongType },
			"JSON of another shape", key, "application/json", `[1]`, false,
		},
		{
			func(de *arrapi.DecodeError) bool { return kind(de) == jsonx.DuplicateName },
			"JSON of another program with a name twice", key, "application/json", `{"service":"proxy","service":"proxy"}`, false,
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
			broken, readErr, err := decodeBody(internalClient(t, tc.key), []byte(tc.body), tc.ct, &out)
			de, ok := errors.AsType[*arrapi.DecodeError](err)
			if readErr != nil || !ok {
				t.Fatalf("readInto = %v, %v; want a *arrapi.DecodeError", readErr, err)
			}
			if !tc.premise(de) {
				t.Fatalf("the presented error does not show the row's premise: ContentType %q, Err %#v", de.ContentType, de.Err)
			}
			if broken != tc.want {
				t.Errorf("broken = %v, want %v", broken, tc.want)
			}
		})
	}
}
