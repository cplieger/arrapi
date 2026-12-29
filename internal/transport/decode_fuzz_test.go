package transport

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
)

// decodeTextGrammar is every text of a decode error: a path holds only names decodeProbe
// declares and indices.
var decodeTextGrammar = regexp.MustCompile(`^arrapi: decode ` + regexp.QuoteMeta(decodePath) + `: (` +
	`the answer is null` +
	`|list item [0-9]+ (is null|has no id of 1 or more)` +
	`|(malformed|invalid utf8|duplicate name|trailing data|wrong type|null item|too deep, over 64)( at byte [0-9]+)?` +
	`( in (\[[0-9*]+\]|\.?(date|id|size|hasFile|ids|nested|eventType|byName|count))+)?` +
	`(: want [a-z]+, got [a-z]+)?` +
	`)$`)

// decodeContentTypes are the answers' Content-Type headers the decode fuzz target
// picks from, with the ContentType each must give.
var decodeContentTypes = []struct{ header, want string }{
	{"application/json; charset=utf-8", "application/json"},
	{"Text/HTML", "Text/HTML"},
	{"", ""},
	{"application/problem+json \t; q=1", "application/problem+json"},
}

func FuzzDecodeErrorTextIsArrapis(f *testing.F) {
	for i, seed := range []string{
		`[{"date":"20241f3c9a7b4e2d8c6a5b3f1e0d9c8b"}]`,
		`[{"id":99999999999999999999999999}]`,
		`[{"hasFile":"x"}]`,
		`[{"nested":{"count":true}}]`,
		`[{"eventType":{"k":"v"}}]`,
		`{"id":1}`,
		`[1]`,
		`{not json`,
	} {
		f.Add([]byte(seed), uint8(i))
	}
	c, err := New("http://sonarr:8989", masked.NewSecret("unrelated-client-key"), Config{})
	if err != nil {
		f.Fatalf("New: %v", err)
	}
	f.Cleanup(c.Close)
	f.Fuzz(func(t *testing.T, body []byte, pick uint8) {
		ct := decodeContentTypes[int(pick)%len(decodeContentTypes)]
		var out []decodeProbe
		_, _, err := decodeBody(c, body, ct.header, &out)
		if err == nil {
			return
		}
		if !decodeTextGrammar.MatchString(err.Error()) {
			t.Fatalf("decode error %q is not one of arrapi's sentences", err)
		}
		if de, _ := errors.AsType[*arrapi.DecodeError](err); de.ContentType != ct.want {
			t.Fatalf("Content-Type %q gave ContentType %q, want %q", ct.header, de.ContentType, ct.want)
		}
	})
}

// jpegType spells the letters out, since ASCII case is the only folding a media
// type allows.
var jpegType = regexp.MustCompile(`^[ \t]*[Ii][Mm][Aa][Gg][Ee]/[Jj][Pp][Ee][Gg][ \t]*$`)

func FuzzGetFileContentType(f *testing.F) {
	for _, seed := range []string{
		"image/jpeg",
		"IMAGE/JPEG; charset=binary",
		"image/jpeg,",
		"image/jpeg2000",
		"image/jpeg; =x",
		"text/html",
		"",
		"image/jpeg\r\nX-Injected: 1",
		"image/" + strings.Repeat("j", 200),
		"\x1b[31mimage/jpeg",
		"\u0130mage/jpeg",
	} {
		f.Add(seed)
	}
	c, err := New("http://sonarr:8989", masked.NewSecret("unrelated-client-key"), Config{})
	if err != nil {
		f.Fatalf("New: %v", err)
	}
	f.Cleanup(c.Close)
	f.Fuzz(func(t *testing.T, header string) {
		var out []byte
		a := &attempt{method: http.MethodGet, path: decodePath, shown: decodePath, limit: MaxObjectBytes, media: "image/jpeg", out: &out}
		resp := &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Content-Type": {header}},
			Body:          io.NopCloser(strings.NewReader("\xff\xd8\xff")),
			ContentLength: -1,
		}
		_, readErr, err := c.readInto(a, resp)
		if readErr != nil {
			t.Fatalf("readInto: read error %v", readErr)
		}
		// mime.ParseMediaType judges the parameters. The type before them is judged
		// here, since that function folds U+0130 to "i" and trims a line break,
		// where RFC 9110 section 5.6.3 allows a space or a tab alone.
		_, _, perr := mime.ParseMediaType(header)
		raw, _, _ := strings.Cut(header, ";")
		if want := perr == nil && jpegType.MatchString(raw); (err == nil) != want {
			t.Fatalf("Content-Type %q: accepted %v, want %v (err %v)", header, err == nil, want, err)
		}
		if err == nil {
			if string(out) != "\xff\xd8\xff" {
				t.Fatalf("accepted %q, want the body", out)
			}
			return
		}
		de, ok := errors.AsType[*arrapi.DecodeError](err)
		if !ok {
			t.Fatalf("refusal %T %v, want *arrapi.DecodeError", err, err)
		}
		if strings.ContainsAny(de.ContentType, "\r\n") || len(de.ContentType) > ServerTextBytes {
			t.Fatalf("ContentType %q is not one line of at most %d bytes", de.ContentType, ServerTextBytes)
		}
		if out != nil {
			t.Fatalf("refusal left out = %q", out)
		}
	})
}
