package detect

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/arrapi/v3/internal/transport"
	"github.com/cplieger/go/httpclient/v2"
)

// budget is one call's attempt budget, wait base and log destination.
type budget struct {
	logger   *slog.Logger
	obs      httpclient.Observer
	app      string
	base     time.Duration
	attempts int
	errText  bool // Config.LogErrText
}

func budgetOf(t *transport.Client, app string) budget {
	cfg := t.Config()
	return budget{
		logger: cfg.Logger, app: app, obs: cfg.Observer,
		base: cfg.BaseDelay, attempts: cfg.MaxAttempts, errText: cfg.LogErrText,
	}
}

// mover is how a read reaches another detection; nil for probes and commands.
type mover struct {
	current func() *transport.Detection                         // an installed current detection, reused with zero runs
	run     func(context.Context) (*transport.Detection, error) // lead or join one run, which installs its detection
	accept  func(*transport.Detection) error                    // nil admits every detection; a pinned read's admits only the pin's server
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
)

// callState is the loop's own state: the inputs of the budget table that Decide
// does not give, and the call's observation.
type callState struct {
	cur     *transport.Detection
	drawn   *transport.Detection // cur without a self mark
	ob      observation
	backoff time.Duration
	sends   int
	passes  int
	ran     bool
	reused  bool
}

// loop sends attempts until the budget table says Done; it is the only code that
// retries a request or sends it again on another detection. d is the call's
// detection, nil for a probe; ran says it came from a run the call led or joined.
// Each pass opens an attempt and settles it with the wait that follows it, zero when
// the call ends on it, and the call ends on its outcome, so one loop call is one
// observed arrapi call.
func loop(ctx context.Context, b budget, d *transport.Detection, ran bool,
	send func(context.Context, *transport.Detection) transport.Result, m *mover,
) error {
	st := &callState{cur: d, drawn: d, ran: ran, backoff: b.base, ob: newObservation(b.obs)}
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
			wait, err = st.fresh(ctx, b, r, m)
		default:
			if r.Err == nil && st.passes > 1 {
				b.logger.Debug("arrapi succeeded after retry", "attempts", st.sends)
			}
			st.ob.settle(0)
			return st.ob.finish(r.Err)
		}
		// The attempt is settled here, where the loop knows whether another follows:
		// a sleep no attempt follows is not the attempt's wait.
		st.ob.settle(wait)
		if err != nil {
			return st.ob.finish(err)
		}
	}
}

// retry is L2: wait, then send again on the same detection, or on the self mark the
// attempt's Result carries; on the detection as drawn when it carries none. It
// returns the wait to report on the attempt it followed.
func (st *callState) retry(ctx context.Context, b budget, r transport.Result) (time.Duration, error) {
	if st.sends >= b.attempts {
		return 0, st.exhausted(ctx, b, r, boundAttempts)
	}
	delay, err := st.wait(ctx, r)
	if err != nil {
		return delay, err
	}
	if st.cur != nil && st.cur.SelfMark() != 0 {
		if r.SelfMark != 0 {
			st.cur = st.drawn.UnderSelfMark(r.SelfMark)
		} else {
			st.cur = st.drawn
		}
	}
	st.logRetry(b, r, delay, false)
	return delay, nil
}

// fresh is L3 to L8: the detection the attempt was sent on is stale. Like retry, it
// returns the wait to report on the attempt it followed.
func (st *callState) fresh(ctx context.Context, b budget, r transport.Result, m *mover) (time.Duration, error) {
	if st.sends >= b.attempts {
		return 0, st.exhausted(ctx, b, r, boundAttempts)
	}
	own := r.SelfMark != 0 && (r.Verdict == transport.VerdictUnidentified || r.Verdict == transport.VerdictTransport)
	if !own {
		// L6 to L8 move at once: outside evidence means the answer may be another
		// server's, so it neither delays the move nor lends it its Retry-After.
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return st.move(ctx, b, r, m, 0)
	}
	// The wait comes before any detection is drawn, so a move lands on one drawn
	// after it.
	delay, err := st.wait(ctx, r)
	if err != nil {
		return delay, err
	}
	if st.ran || st.reused {
		st.cur = st.drawn.UnderSelfMark(r.SelfMark)
		st.logRetry(b, r, delay, false)
		return delay, nil
	}
	return st.move(ctx, b, r, m, delay)
}

// move reuses an installed current detection once, else leads or joins the call's
// one run; with both spent the call is Done. An ending returns no wait, since no
// attempt follows the sleep delay may hold.
func (st *callState) move(ctx context.Context, b budget, r transport.Result, m *mover,
	delay time.Duration,
) (time.Duration, error) {
	if !st.reused {
		if d := m.current(); d != nil {
			if err := m.admit(d); err != nil {
				return 0, err
			}
			st.reused = true
			st.cur, st.drawn = d, d
			st.logRetry(b, r, delay, true)
			return delay, nil
		}
	}
	if st.ran {
		return 0, st.exhausted(ctx, b, r, boundDetection)
	}
	st.logRetry(b, r, delay, true)
	d, err := m.run(ctx)
	if err != nil {
		return 0, err
	}
	if err := m.admit(d); err != nil {
		return 0, err
	}
	st.ran = true
	st.cur, st.drawn = d, d
	return delay, nil
}

// wait sleeps before an L2 retry or an own header-less Fresh (L3 to L5) and returns
// the delay it took: the attempt's Retry-After when positive, else the doubling
// jittered backoff. The delay comes back with a context's error too, so an attempt
// whose wait the context cut short still carries it; a context already ended ends
// the call with no wait.
func (st *callState) wait(ctx context.Context, r transport.Result) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	d := httpclient.JitteredBackoff(st.backoff)
	if h, ok := errors.AsType[httpclient.RetryAfterHint](r.Err); ok && h.RetryAfterHint() > 0 {
		d = h.RetryAfterHint()
	}
	st.backoff = httpclient.SafeDouble(st.backoff)
	return d, httpclient.SleepCtx(ctx, d)
}

func (st *callState) logRetry(b budget, r transport.Result, delay time.Duration, fresh bool) {
	b.logger.Debug("arrapi failed, retrying", attemptAttrs(b, r,
		"attempt", st.passes, "max", b.attempts, "delay", delay.String(), "fresh", fresh)...)
}

// attemptAttrs is lead followed by the failed attempt's app, path, status when there is
// one, and error as transport.LogError renders it.
func attemptAttrs(b budget, r transport.Result, lead ...any) []any {
	attrs := append(make([]any, 0, len(lead)+8), lead...)
	attrs = append(attrs, "app", b.app, "path", r.Path)
	if code := transport.StatusCode(r.Err); code != 0 {
		attrs = append(attrs, "status", code)
	}
	return append(attrs, "error", transport.LogError(r.Err, b.errText))
}

// exhausted ends a call whose Retry or Fresh the budget table turned into Done.
func (st *callState) exhausted(ctx context.Context, b budget, r transport.Result, bound string) error {
	level := slog.LevelDebug
	if b.attempts > 1 {
		level = slog.LevelWarn
	}
	b.logger.Log(ctx, level, "arrapi retries exhausted", attemptAttrs(b, r, "attempts", st.sends, "bound", bound)...)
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
		b.logger.Info("arrapi: server version changed", "app", b.app, "from", e.From, "to", e.To)
	}
}
