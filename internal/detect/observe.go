package detect

import (
	"errors"
	"time"

	"github.com/cplieger/arrapi/v3/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
)

// observation is one arrapi call's state on its way to its httpclient.Observer: the
// attempt in progress and the call's start. One loop call is one observed call, so a
// probe, a read and a command each number their own attempts from 1, and a detection
// a read runs mid-call reports its probes as the calls they are. The records are
// built as httpclient.Do builds its own, the door with this shape: a retry loop above
// a function that performs one attempt and returns an error. With neither func set it
// is off: every method returns at once.
type observation struct {
	obs     httpclient.Observer
	start   time.Time
	attempt httpclient.Attempt
	on      bool
}

// newObservation returns the observation by value, so the loop's copy stays on its stack.
func newObservation(obs httpclient.Observer) observation {
	o := observation{obs: obs, on: obs.Attempt != nil || obs.Outcome != nil}
	if o.on {
		o.start = time.Now()
	}
	return o
}

// begin opens the call's next attempt, numbered from 1.
func (o *observation) begin() {
	if o.on {
		o.attempt = httpclient.Attempt{Number: o.attempt.Number + 1, Start: time.Now()}
	}
}

// end closes the open attempt with r's error, redacted, and the status and
// Retry-After that error carries, read before the redaction as httpclient does.
func (o *observation) end(r transport.Result) {
	if !o.on {
		return
	}
	a := &o.attempt
	a.Duration = time.Since(a.Start)
	a.Err = httpclient.LogSafeError(r.Err)
	a.Status, a.RetryAfter, a.Cause = transport.StatusCode(r.Err), retryAfterOf(r.Err), httpclient.CauseOf(a.Err)
}

// retryAfterOf is the Retry-After err carries, clamped to [0,
// httpclient.RetryAfterCap] as httpclient reads it from a Do attempt's error; 0 when
// it carries none.
func retryAfterOf(err error) time.Duration {
	h, ok := errors.AsType[httpclient.RetryAfterHint](err)
	if !ok {
		return 0
	}
	return min(max(h.RetryAfterHint(), 0), httpclient.RetryAfterCap)
}

// settle reports the open attempt with the wait that follows it, zero when the call
// ends on it. The loop calls it once per attempt, once it knows whether another
// follows, except for an attempt whose wait a canceled context cut short: that one
// keeps its wait, as httpclient.Attempt.Wait documents.
func (o *observation) settle(wait time.Duration) {
	if o.on && o.obs.Attempt != nil {
		o.attempt.Wait = wait
		o.obs.Attempt(o.attempt)
	}
}

// finish reports the call's outcome with err redacted and returns err unchanged, so
// the loop can end with return o.finish(err). Attempts is the last attempt's number,
// which is how many were reported.
func (o *observation) finish(err error) error {
	if o.on && o.obs.Outcome != nil {
		o.obs.Outcome(httpclient.Outcome{
			Err: httpclient.LogSafeError(err), Duration: time.Since(o.start), Attempts: o.attempt.Number,
		})
	}
	return err
}
