package arrapi_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestKindOf(t *testing.T) {
	status := func(code int) error { return &arrapi.StatusError{Code: code, Path: "/api/v3/series"} }
	unsupported := func(r arrapi.UnsupportedReason) error { return &arrapi.UnsupportedAPIError{Reason: r} }
	changed := &arrapi.ServerChangedError{Status: &arrapi.StatusError{Code: 404}, From: "4.0.20.3014"}
	decode := &arrapi.DecodeError{Path: "/api/v3/series"}
	tooLarge := &arrapi.ResponseTooLargeError{Path: "/api/v3/series", Limit: 1}
	for name, tc := range map[string]struct {
		err  error
		want arrapi.ErrorKind
	}{
		"nil":                              {nil, arrapi.KindUnknown},
		"an error of another package":      {errors.New("dial tcp: connection refused"), arrapi.KindUnknown},
		"a command that may have run":      {fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, changed), arrapi.KindOutcomeUnknown},
		"a canceled command that may have": {fmt.Errorf("%w: %w", arrapi.ErrCommandOutcomeUnknown, context.Canceled), arrapi.KindOutcomeUnknown},
		"a command that was not sent":      {fmt.Errorf("%w: %w", arrapi.ErrCommandNotSent, changed), arrapi.KindNotSent},
		"a canceled call":                  {fmt.Errorf("read: %w", context.Canceled), arrapi.KindCanceled},
		"a deadline":                       {fmt.Errorf("read: %w", context.DeadlineExceeded), arrapi.KindNoAnswer},
		"a changed server over its 404":    {changed, arrapi.KindChanged},
		"no arr at the address":            {&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonNotAPI, Err: decode}, arrapi.KindNotAPI},
		"a damaged status":                 {&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonDamagedAnswer, Err: decode}, arrapi.KindBadAnswer},
		"api v5 not reachable":             {unsupported(arrapi.ReasonV5Unreachable), arrapi.KindUnsupported},
		"an unsupported version":           {unsupported(arrapi.ReasonUnsupportedVersion), arrapi.KindUnsupported},
		"an unknown generation":            {unsupported(arrapi.ReasonUnknownGeneration), arrapi.KindUnsupported},
		"another application":              {unsupported(arrapi.ReasonWrongApp), arrapi.KindUnsupported},
		"no version header":                {unsupported(arrapi.ReasonNoVersionHeader), arrapi.KindUnsupported},
		"a refused redirect":               {&arrapi.RedirectRefusedError{Reason: arrapi.RedirectTooMany}, arrapi.KindRedirect},
		"401":                              {status(401), arrapi.KindUnauthorized},
		"403":                              {status(403), arrapi.KindForbidden},
		"404":                              {status(404), arrapi.KindRefused},
		"404 of the server itself":         {&arrapi.StatusError{Code: 404, Attributed: true}, arrapi.KindNotFound},
		"429":                              {status(429), arrapi.KindRateLimited},
		"408":                              {status(408), arrapi.KindTransient},
		"503":                              {status(503), arrapi.KindTransient},
		"a 301 to a command":               {status(301), arrapi.KindRedirect},
		"a 307 to a command":               {status(307), arrapi.KindRedirect},
		"304":                              {status(304), arrapi.KindRefused},
		"400":                              {status(400), arrapi.KindRefused},
		"a 204 to a read":                  {status(204), arrapi.KindRefused},
		"a grab refused with a 404":        {&arrapi.GrabError{Err: &arrapi.StatusError{Code: 404}, Reason: arrapi.GrabNotCached}, arrapi.KindRefused},
		"an answer that does not decode":   {decode, arrapi.KindBadAnswer},
		"an answer over its cap":           {tooLarge, arrapi.KindBadAnswer},
		"a connection check":               {&arrapi.CheckError{Err: status(401), Reason: arrapi.CheckKey}, arrapi.KindUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			if got := arrapi.KindOf(tc.err); got != tc.want {
				t.Errorf("KindOf = %v, want %v", got, tc.want)
			}
		})
	}
}
