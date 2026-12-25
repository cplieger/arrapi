package grabfail_test

import (
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/grabfail"
)

// FuzzReason: a reason only for 404 or 409, whose sentence opens the message; and
// each refusal around fuzzed text keeps its reason at its own code alone.
func FuzzReason(f *testing.F) {
	for _, msg := range []string{cacheMiss, unparsed, noSeries, noMovie, indexerFailed, indexerFailedX, "", "Not Found", " " + cacheMiss, "Unable to , will need to be manually provided"} {
		for _, code := range []int{404, 409, 500} {
			f.Add(code, msg)
		}
	}
	heads := map[arrapi.GrabReason]string{
		arrapi.GrabNotCached:   cacheMiss,
		arrapi.GrabUnmapped:    "Unable to ",
		arrapi.GrabUnavailable: indexerFailed,
	}
	f.Fuzz(func(t *testing.T, code int, msg string) {
		if r := grabfail.Reason(code, msg); r != 0 {
			if head, known := heads[r]; !known || (code != 404 && code != 409) || !strings.HasPrefix(msg, head) {
				t.Fatalf("Reason(%d, %q) = %d, want a reason only for 404 or 409 whose sentence opens the message", code, msg, r)
			}
		}
		for _, c := range []struct {
			msg  string
			code int
			want arrapi.GrabReason
		}{
			{indexerFailed + ": " + msg, 409, arrapi.GrabUnavailable},
			{indexerFailed + ": " + msg, 404, 0},
			{"Unable to " + msg + ", will need to be manually provided", 404, arrapi.GrabUnmapped},
			{"Unable to " + msg + ", will need to be manually provided", 409, 0},
		} {
			if got := grabfail.Reason(c.code, c.msg); got != c.want {
				t.Fatalf("Reason(%d, %q) = %d, want %d", c.code, c.msg, got, c.want)
			}
		}
		if got := grabfail.Reason(404, cacheMiss+msg); (got == arrapi.GrabNotCached) != (msg == "") {
			t.Fatalf("Reason(404, %q) = %d, want GrabNotCached for the sentence alone", cacheMiss+msg, got)
		}
	})
}

// FuzzMask: each masker leaves its input whole, or keeps a prefix of it and appends
// the mask. The prefix ends no later than the first scheme MaskText sees, holds none,
// and no key occurrence of the input runs across its end; so the output never grows
// and no byte the input planted after a scheme survives.
func FuzzMask(f *testing.F) {
	f.Add("Unable to add magnet:?tr=x", "k")
	f.Add(`{"message":"\u006dagnet\u003a?tr=x"}`, "k")
	f.Add(`{"message":"a \\u006dagnet:?tr=x"}`, "k")
	f.Add("add premagnet:?tr=x", "premagnet")
	f.Add("add aaaamagnet:x", "aaa")
	f.Add("MaGnEt:magnet:x", "gn")
	f.Fuzz(func(t *testing.T, s, key string) {
		if !strings.ContainsAny(s, "mM\\") {
			for name, mask := range map[string]func(string, string) string{"MaskText": grabfail.MaskText, "MaskBody": grabfail.MaskBody} {
				if got := mask(s+"magnet:x magnet:PASSKEY0451", ""); got != s+"[***]" {
					t.Fatalf("%s(%q + two schemes) = %q, want the text before the first one and the mask", name, s, got)
				}
			}
		}
		for name, mask := range map[string]func(string, string) string{"MaskText": grabfail.MaskText, "MaskBody": grabfail.MaskBody} {
			if planted := mask(s+"magnet:PASSKEY0451", key); !strings.Contains(s, "PASSKEY0451") && strings.Contains(planted, "PASSKEY0451") {
				t.Fatalf("%s kept the text after a planted scheme: %q", name, planted)
			}
			out := mask(s, key)
			if out == s {
				if name == "MaskText" && strings.Contains(strings.ToLower(s), "magnet:") && !strings.ContainsFunc(s, nonASCII) {
					t.Fatalf("MaskText left a magnet scheme in %q", s)
				}
				continue
			}
			kept, ok := strings.CutSuffix(out, "[***]")
			if !ok || !strings.HasPrefix(s, kept) || len(out) > len(s) {
				t.Fatalf("%s(%q, %q) = %q, want a prefix of the input and the mask", name, s, key, out)
			}
			if name == "MaskText" && strings.Contains(strings.ToLower(kept), "magnet:") {
				t.Fatalf("MaskText(%q) kept a magnet scheme in %q", s, kept)
			}
			for i := 0; key != "" && i < len(kept); i++ {
				if strings.HasPrefix(s[i:], key) && i+len(key) > len(kept) {
					t.Fatalf("%s(%q, %q) = %q: the kept text ends in a key fragment", name, s, key, out)
				}
			}
		}
	})
}

// nonASCII reports a rune strings.ToLower could fold into an ASCII letter.
func nonASCII(r rune) bool { return r > 0x7f }
