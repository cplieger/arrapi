package detect

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
)

// budget is one call's attempt budget, wait base and log destination.
type budget struct {
	log      func() *slog.Logger // asked for each record
	obs      httpclient.Observer
	app      string
	base     time.Duration
	attempts int
	errText  bool  // Config.LogErrText
	late     *bool // set when a deadline ends a call that had an attempt left; nil for none to tell
}

func budgetOf(t *transport.Client, app string) budget {
	cfg := t.Config()
	return budget{
		log: cfg.Log, app: app, obs: cfg.Observer,
		base: cfg.BaseDelay, attempts: cfg.MaxAttempts, errText: cfg.LogErrText,
	}
}

// mover is how a read reaches another detection; nil for probes and commands.
type mover struct {
	current func() *transport.Detection                         // an installed current detection, reused with zero runs
	run     func(context.Context) (*transport.Detection, error) // lead or join one run, which installs its detection
	accept  func(*transport.Detection) error                    // nil admits every detection; a pinned read's admits only the pin's server
}

// runFailed is the error of a call whose run failed with err after r. A pinned read's is
// the server change that asked for the run, since its server is gone whatever the new
// one's status path answers.
func (m *mover) runFailed(ctx context.Context, r transport.Result, err error) error {
	if e, ok := errors.AsType[*arrapi.ServerChangedError](r.Err); ok && e.To != "" && m.accept != nil && ctx.Err() == nil {
		return r.Err
	}
	return err
}

func (m *mover) admit(d *transport.Detection) error {
	if m.accept == nil {
		return nil
	}
	return m.accept(d)
}

// The bound that ended a call, the exhaustion record's "bound" attr.
const (
	boundAttempts  = "attempts"
	boundDetection = "detection"
	boundDeadline  = "deadline"
)

// callState is what the loop knows of its call beside the last attempt's result.
type callState struct {
	cur     *transport.Detection
	ob      observation
	backoff time.Duration
	sends   int
	passes  int
	ran     bool
	reused  bool
}

// loop sends attempts until the call is done; it is the only code that
// retries a request or sends it again on another detection. d is the call's
// detection, nil for a probe; ran says it came from a run the call led or joined.
// Each pass opens an attempt and settles it with the wait that follows it, zero when
// the call ends on it, and the call ends on its outcome, so one loop call is one
// observed arrapi call.
func loop(ctx context.Context, b budget, d *transport.Detection, ran bool,
	send func(context.Context, *transport.Detection) transport.Result, m *mover,
) error {
	st := &callState{cur: d, ran: ran, backoff: b.base, ob: newObservation(b.obs)}
	for {
		st.ob.begin()
		r := send(ctx, st.cur)
		st.ob.end(r)
		st.passes++
		if r.Sent {
			st.sends++
		}
		logChanged(b, r)
		var wait time.Duration
		var err error
		switch {
		case r.Next == transport.NextRetry:
			wait, err = st.retry(ctx, b, r)
		case r.Next == transport.NextFresh && m != nil:
			err = st.move(ctx, b, r, m)
		default:
			if r.Err == nil && st.passes > 1 {
				b.log().Debug("arrapi.request.recovered", "attempts", st.sends)
			}
			st.ob.settle(0)
			return st.ob.finish(r.Err)
		}
		st.ob.settle(wait)
		if err != nil {
			return st.ob.finish(err)
		}
	}
}

// retry waits, then sends again on the same detection. It returns the wait to report on
// the attempt it followed.
func (st *callState) retry(ctx context.Context, b budget, r transport.Result) (time.Duration, error) {
	if st.sends >= b.attempts {
		return 0, st.exhausted(ctx, b, r, boundAttempts)
	}
	delay, err := st.wait(ctx, b, r)
	if err != nil {
		return delay, err
	}
	st.logRetry(b, r, delay, false)
	return delay, nil
}

// move sends again on a detection of the server that answers now: an installed one
// once, else that of the call's one run; with both spent the call is Done. It waits
// nothing, since the answer that asks for it came from another server.
func (st *callState) move(ctx context.Context, b budget, r transport.Result, m *mover) error {
	if st.sends >= b.attempts {
		return st.exhausted(ctx, b, r, boundAttempts)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !st.reused {
		if d := m.current(); d != nil {
			st.reused = true
			return st.moveTo(b, r, m, d)
		}
	}
	if st.ran {
		return st.exhausted(ctx, b, r, boundDetection)
	}
	d, err := m.run(ctx)
	if err != nil {
		return m.runFailed(ctx, r, err)
	}
	st.ran = true
	return st.moveTo(b, r, m, d)
}

func (st *callState) moveTo(b budget, r transport.Result, m *mover, d *transport.Detection) error {
	if err := m.admit(d); err != nil {
		return err
	}
	st.cur = d
	st.logRetry(b, r, 0, true)
	return nil
}

// wait sleeps before a retry and returns the delay it took: the attempt's Retry-After
// when positive, else the doubling jittered backoff. The delay comes back with a
// context's error too, so an attempt whose wait the context cut short still carries it;
// a context already ended ends the call with no wait, and a wait that would outlast the
// deadline ends it at once with the attempt's own failure, which says more than the deadline.
func (st *callState) wait(ctx context.Context, b budget, r transport.Result) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	d := httpclient.JitteredBackoff(st.backoff)
	if r.RetryAfter > 0 {
		d = r.RetryAfter
	}
	end, _ := ctx.Deadline() // the zero time without one, long past
	if left := time.Until(end); left > 0 && left <= d {
		if b.late != nil {
			*b.late = true
		}
		return 0, st.exhausted(ctx, b, r, boundDeadline)
	}
	st.backoff = httpclient.SafeDouble(st.backoff)
	return d, httpclient.SleepCtx(ctx, d)
}

func (st *callState) logRetry(b budget, r transport.Result, delay time.Duration, fresh bool) {
	b.log().Debug("arrapi.request.retrying", attemptAttrs(b, r,
		"attempt", st.passes, "max", b.attempts, "delay", delay.String(), "fresh", fresh)...)
}

// attemptAttrs is lead followed by the failed attempt's app, path, status when there is
// one, and error as transport.LogError renders it.
func attemptAttrs(b budget, r transport.Result, lead ...any) []any {
	attrs := append(make([]any, 0, len(lead)+8), lead...)
	attrs = append(attrs, "app", b.app, "path", r.Path)
	if r.Status != 0 {
		attrs = append(attrs, "status", r.Status)
	}
	return append(attrs, "error", transport.LogError(r.Err, b.errText))
}

// exhausted ends a call whose budget has no attempt, detection or time left.
func (st *callState) exhausted(ctx context.Context, b budget, r transport.Result, bound string) error {
	level := slog.LevelDebug
	if b.attempts > 1 {
		level = slog.LevelWarn
	}
	b.log().Log(ctx, level, "arrapi.request.exhausted", attemptAttrs(b, r, "attempts", st.sends, "bound", bound)...)
	return r.Err
}

// logChanged writes the server-change record for an attempt whose error names
// another version; a ServerChangedError with To "" names none.
func logChanged(b budget, r transport.Result) {
	if r.Verdict != transport.VerdictChanged && r.Verdict != transport.VerdictRefused {
		return
	}
	logChangedErr(b, r.Err)
}

func logChangedErr(b budget, err error) {
	if e, ok := errors.AsType[*arrapi.ServerChangedError](err); ok && e.To != "" {
		b.log().Info("arrapi.server.changed", "app", b.app, "from", e.From, "to", e.To)
	}
}
