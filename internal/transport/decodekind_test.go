package transport

import (
	"errors"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/jsonx"
)

// DecodeKind is the kind of the fault err's *arrapi.DecodeError holds, "" for a
// sentence of arrapi's own.
func DecodeKind(t testing.TB, err error) jsonx.Kind {
	t.Helper()
	de, ok := errors.AsType[*arrapi.DecodeError](err)
	if !ok {
		t.Fatalf("error %v (%T) holds no *arrapi.DecodeError", err, err)
	}
	if e, ok := errors.AsType[*jsonx.Error](de.Err); ok {
		return e.Kind
	}
	return ""
}
