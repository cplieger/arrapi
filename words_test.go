package arrapi_test

import (
	"fmt"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestWords(t *testing.T) {
	for v, want := range map[fmt.Stringer]string{
		arrapi.KindUnknown:        "unknown",
		arrapi.KindOutcomeUnknown: "outcome_unknown",
		arrapi.KindNotSent:        "not_sent",
		arrapi.KindCanceled:       "canceled",
		arrapi.KindChanged:        "changed",
		arrapi.KindNotAPI:         "not_api",
		arrapi.KindUnsupported:    "unsupported",
		arrapi.KindRedirect:       "redirect",
		arrapi.KindUnauthorized:   "unauthorized",
		arrapi.KindForbidden:      "forbidden",
		arrapi.KindNotFound:       "not_found",
		arrapi.KindRateLimited:    "rate_limited",
		arrapi.KindTransient:      "transient",
		arrapi.KindRefused:        "refused",
		arrapi.KindBadAnswer:      "bad_answer",
		arrapi.KindNoAnswer:       "no_answer",
		arrapi.KindNoAnswer + 1:   "ErrorKind(16)",
		arrapi.ErrorKind(-1):      "ErrorKind(-1)",

		arrapi.GrabNotCached:   "not_cached",
		arrapi.GrabUnmapped:    "unmapped",
		arrapi.GrabUnavailable: "unavailable",
		arrapi.GrabReason(0):   "GrabReason(0)",

		arrapi.RedirectOtherOrigin:  "other_origin",
		arrapi.RedirectHTTPSUpgrade: "https_upgrade",
		arrapi.RedirectTooMany:      "too_many",
		arrapi.RedirectReason(4):    "RedirectReason(4)",

		arrapi.ReasonV5Unreachable:      "v5_unreachable",
		arrapi.ReasonUnsupportedVersion: "unsupported_version",
		arrapi.ReasonUnknownGeneration:  "unknown_generation",
		arrapi.ReasonWrongApp:           "wrong_app",
		arrapi.ReasonNotAPI:             "not_api",
		arrapi.ReasonNoVersionHeader:    "no_version_header",
		arrapi.ReasonDamagedAnswer:      "damaged_answer",
		arrapi.UnsupportedReason(8):     "UnsupportedReason(8)",

		arrapi.CheckKey:         "key",
		arrapi.CheckBasePath:    "base_path",
		arrapi.CheckURL:         "url",
		arrapi.CheckWrongApp:    "wrong_app",
		arrapi.CheckUnsupported: "unsupported",
		arrapi.CheckNotArrAPI:   "not_arr_api",
		arrapi.CheckServer:      "server",
		arrapi.CheckReason(8):   "CheckReason(8)",
	} {
		if got := v.String(); got != want {
			t.Errorf("%T(%d) = %q, want %q", v, v, got, want)
		}
	}
}
