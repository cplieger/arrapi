package transport_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
)

func TestLogError(t *testing.T) {
	err := &arrapi.StatusError{Code: 503, Path: "/api/v3/series", Message: "server text"}
	if got := transport.LogError(err, false); got != "transient" {
		t.Errorf("LogError(err, false) = %v, want the kind's word", got)
	}
	got, ok := transport.LogError(err, true).(error)
	if !ok || !errors.Is(got, err) {
		t.Errorf("LogError(err, true) = %v, want the error itself", got)
	}
	if strings.Contains(got.Error(), "server text") {
		t.Errorf("LogError(err, true) = %q, holds the server's message", got)
	}
}
