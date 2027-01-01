package grabfail_test

import (
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/grabfail"
)

// The arrs' own refusal sentences, from Sonarr's (API v3 and v5) and Radarr's
// ReleaseController.cs.
const (
	cacheMiss      = "Couldn't find requested release in cache, try searching again"
	unparsed       = "Unable to parse episodes in the release, will need to be manually provided"
	noSeries       = "Unable to find matching series and episodes, will need to be manually provided"
	noMovie        = "Unable to find matching movie, will need to be manually provided"
	indexerFailed  = "Getting release from indexer failed"
	indexerFailedX = "Getting release from indexer failed: Connection refused"
)

func TestReasonReadsTheArrsSentences(t *testing.T) {
	for name, tc := range map[string]struct {
		msg  string
		code int
		want arrapi.GrabReason
	}{
		"the cache miss":                       {cacheMiss, 404, arrapi.GrabNotCached},
		"episodes not parsed":                  {unparsed, 404, arrapi.GrabUnmapped},
		"no matching series":                   {noSeries, 404, arrapi.GrabUnmapped},
		"no matching movie":                    {noMovie, 404, arrapi.GrabUnmapped},
		"the indexer failed":                   {indexerFailed, 409, arrapi.GrabUnavailable},
		"Sonarr 5's indexer failure and cause": {indexerFailedX, 409, arrapi.GrabUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			if got := grabfail.Reason(tc.code, tc.msg); got != tc.want {
				t.Errorf("Reason(%d, %q) = %d, want %d", tc.code, tc.msg, got, tc.want)
			}
		})
	}
}

func TestReasonRefusesAnyOtherAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		msg  string
		code int
	}{
		"a proxy's 404":                      {"Not Found", 404},
		"no message":                         {"", 404},
		"a 409 database constraint":          {"UNIQUE constraint failed: History.Id", 409},
		"a 500 with the cache sentence":      {cacheMiss, 500},
		"a 409 with the cache sentence":      {cacheMiss, 409},
		"a 404 with the indexer sentence":    {indexerFailed, 404},
		"a 409 with the unmapped sentence":   {noSeries, 409},
		"the indexer sentence run on":        {indexerFailed + "ed", 409},
		"the cache sentence in another case": {"couldn't find requested release in cache, try searching again", 404},
		"the unmapped head alone":            {"Unable to find matching series", 404},
		"the unmapped tail alone":            {"Release, will need to be manually provided", 404},
		"a sentence padded by spaces":        {" " + cacheMiss, 404},
		"a 302":                              {cacheMiss, 302},
	} {
		t.Run(name, func(t *testing.T) {
			if got := grabfail.Reason(tc.code, tc.msg); got != 0 {
				t.Errorf("Reason(%d, %q) = %d, want 0", tc.code, tc.msg, got)
			}
		})
	}
}

// Sonarr 5's 409 quotes its download error, and TorrentClientBase's
// "Failed to parse magnetlink for episode '{0}': '{1}'" quotes the release's magnet
// link, whose announce URL can hold a private tracker's passkey.
const passkey = "PASSKEY0451"

func TestMaskText(t *testing.T) {
	head := indexerFailed + ": Failed to parse magnetlink for episode 'Show S01E01': '"
	for name, tc := range map[string]struct {
		in, key, want string
	}{
		"Sonarr 5's magnet parse failure":       {head + "magnet:?xt=urn:btih:zz&tr=https%3A%2F%2Ftracker.example%2Fannounce%2F" + passkey + "'", "k", head + "[***]"},
		"a display name holding a space":        {head + "magnet:?xt=urn:btih:zz&dn=Frieren Beyond Journeys End&tr=" + passkey + "'", "k", head + "[***]"},
		"a display name holding a quote":        {head + `magnet:?xt=urn:btih:zz&dn=Show."Quoted"&tr=` + passkey + "'", "k", head + "[***]"},
		"a display name holding a line break":   {head + "magnet:?dn=Show\r\nS01&tr=" + passkey + "'", "k", head + "[***]"},
		"two links, the first in another case":  {"Unable to add MAGNET:?tr=" + passkey + " or magnet:?tr=" + passkey, "k", "Unable to add [***]"},
		"the scheme alone":                      {indexerFailed + ": magnet:", "k", indexerFailed + ": [***]"},
		"the scheme split by a non-ASCII fold":  {indexerFailed + ": magneт:" + passkey, "k", indexerFailed + ": magneт:" + passkey},
		"a key the scheme ends inside":          {"add premagnet:?tr=" + passkey, "premagnet", "add [***]"},
		"a key at the start of the text":        {"premagnet:?tr=" + passkey, "premagnet", "[***]"},
		"a chain of overlapping keys":           {"x amamamagnet:?tr=" + passkey, "amam", "x [***]"},
		"key bytes before the scheme, no split": {"add aaaamagnet:?tr=" + passkey, "aaa", "add aaaa[***]"},
		"a key that is the scheme's start":      {"add magnet:?tr=" + passkey, "magnet", "add [***]"},
		"a key the cut does not split":          {"a k magnet:?tr=" + passkey, "k", "a k [***]"},
		"no link":                               {indexerFailedX, "k", indexerFailedX},
	} {
		t.Run(name, func(t *testing.T) {
			if got := grabfail.MaskText(tc.in, tc.key); got != tc.want {
				t.Errorf("MaskText(%q, %q) = %q, want %q", tc.in, tc.key, got, tc.want)
			}
		})
	}
}

func TestMaskBody(t *testing.T) {
	jsonHead := `{"message":"` + indexerFailed + `: Failed to parse magnetlink for episode 'Show S01E01': '`
	for name, tc := range map[string]struct {
		in, key, want string
	}{
		"Sonarr 5's magnet parse failure":      {jsonHead + `magnet:?xt=urn:btih:zz&tr=` + passkey + `'"}`, "k", jsonHead + "[***]"},
		"the colon escaped":                    {jsonHead + `magnet\u003a?tr=` + passkey + `"}`, "k", jsonHead + "[***]"},
		"the first letter escaped":             {jsonHead + `\u006dagnet:?tr=` + passkey + `"}`, "k", jsonHead + "[***]"},
		"every letter escaped, any case":       {jsonHead + `\u004D\u0061G\u006eE\u0074\u003A?tr=` + passkey + `"}`, "k", jsonHead + "[***]"},
		"an escaped backslash before u":        {`{"message":"a \\u006dagnet:?tr=x"}`, "k", `{"message":"a \\u006dagnet:?tr=x"}`},
		"an escaped backslash, then one":       {`{"message":"a \\magnet:?tr=` + passkey + `"}`, "k", `{"message":"a \\[***]`},
		"a non-ASCII escape":                   {`{"message":"\u00edagnet:?tr=x"}`, "k", `{"message":"\u00edagnet:?tr=x"}`},
		"an escape of three hex digits":        {`{"message":"\u6dagnet:?tr=x"}`, "k", `{"message":"\u6dagnet:?tr=x"}`},
		"a link the body quotes":               {`"magnet:?tr=` + passkey + `" then magnet:` + passkey, "k", `"[***]`},
		"a body the read cut":                  {`{"message":"` + indexerFailed + `: 'magnet:?tr=` + passkey[:4], "k", `{"message":"` + indexerFailed + `: '[***]`},
		"a body cut right behind the scheme":   {`{"message":"premagnet:`, "premagnet", `{"message":"[***]`},
		"a body cut behind an escaped scheme":  {`{"message":"magnet\u003a`, "k", `{"message":"[***]`},
		"a body cut behind a short escape":     {`{"message":"magnet\:`, "k", `{"message":"[***]`},
		"a body cut inside an escape":          {`{"message":"a \u00`, "k", `{"message":"a \u00`},
		"a body that is not JSON":              {"<p>MaGnEt:?tr=" + passkey + "</p>", "k", "<p>[***]"},
		"a key the scheme ends inside":         {`{"message":"premagnet:?tr=` + passkey + `"}`, "premagnet", `{"message":"[***]`},
		"a key the escaped scheme ends inside": {`{"message":"pre\u006dagnet:?tr=` + passkey + `"}`, "premagnet", `{"message":"[***]`},
		"a key spelled across an escape":       {`{"message":"pr\u0065magnet:?tr=` + passkey + `"}`, "premagnet", `{"message":"[***]`},
		"a key far before the scheme":          {`{"message":"premagnet!! magnet:?tr=` + passkey + `"}`, "premagnet", `{"message":"premagnet!! [***]`},
		"no link":                              {`{"message":"` + indexerFailedX + `"}`, "k", `{"message":"` + indexerFailedX + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			if got := grabfail.MaskBody(tc.in, tc.key); got != tc.want {
				t.Errorf("MaskBody(%q, %q) = %q, want %q", tc.in, tc.key, got, tc.want)
			}
		})
	}
}
