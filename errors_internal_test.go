package arrapi

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/go/httpclient/v2"
)

func TestStatusErrorRetryAfterHint(t *testing.T) {
	e := &StatusError{Code: 503, Path: "/api/v3/series", RetryAfter: 7 * time.Second}
	if got := e.RetryAfterHint(); got != 7*time.Second {
		t.Errorf("RetryAfterHint() = %v, want 7s", got)
	}
	hint, ok := errors.AsType[httpclient.RetryAfterHint](fmt.Errorf("attempt: %w", e))
	if !ok {
		t.Fatal("errors.As(httpclient.RetryAfterHint) found nothing through a wrapper")
	}
	if got := hint.RetryAfterHint(); got != 7*time.Second {
		t.Errorf("httpclient.RetryAfterHint view through a wrapper = %v, want 7s", got)
	}
}
