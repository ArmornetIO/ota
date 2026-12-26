package health

import (
	"context"
	"errors"
	"time"
)

// Outcome is the gate's verdict on a new version.
type Outcome struct {
	Commit bool
	Reason string
}

// Gate decides whether a freshly started version is kept.
//
// It commits once the source has reported OK continuously for SteadyWindow, or
// as soon as the program calls Commit. It rolls back on FatalError, or when the
// deadline passes without either. Anything else (Starting, RecoverableError,
// PermanentError, Stopping) keeps it waiting and resets the steady window,
// because a single good sample between bad ones is not evidence of health.
type Gate struct {
	Source       Source
	SteadyWindow time.Duration
	Deadline     time.Time
	// Poll is how often Source is asked. Defaults to one second.
	Poll time.Duration
	// Committed is closed by the program's explicit commit.
	Committed <-chan struct{}
	// Now is for tests.
	Now func() time.Time
}

// Run blocks until the gate decides or ctx ends; a cancelled context is a
// rollback, since nothing proved the version healthy.
func (g Gate) Run(ctx context.Context) Outcome {
	g = g.withDefaults()
	t := time.NewTicker(g.Poll)
	defer t.Stop()

	w := window{length: g.SteadyWindow}
	if o, done := g.sample(ctx, &w); done {
		return o
	}
	for {
		select {
		case <-ctx.Done():
			return Outcome{Reason: "gate cancelled before the version proved healthy"}
		case <-g.Committed:
			return Outcome{Commit: true, Reason: "committed by the program"}
		case <-t.C:
			if o, done := g.sample(ctx, &w); done {
				return o
			}
		}
	}
}

func (g Gate) withDefaults() Gate {
	if g.Now == nil {
		g.Now = time.Now
	}
	if g.Poll <= 0 {
		g.Poll = time.Second
	}
	return g
}

// sample asks the source once, unless the deadline has already passed, and
// judges the answer.
func (g Gate) sample(ctx context.Context, w *window) (Outcome, bool) {
	if !g.Now().Before(g.Deadline) {
		return Outcome{Reason: "not healthy before the commit deadline"}, true
	}
	st, err := g.Source.Status(ctx)
	return w.observe(g.Now(), st, err)
}

// window tracks the current unbroken run of OK samples, which must last
// length before the gate commits.
type window struct {
	length time.Duration
	since  time.Time
}

// observe judges one sample taken at now. done is false while the gate should
// keep waiting.
func (w *window) observe(now time.Time, st string, err error) (o Outcome, done bool) {
	switch {
	case errors.Is(err, ErrCommitOnly):
		// The source never reports; only Commit or the deadline decide.
	case err != nil:
		w.since = time.Time{}
	case st == StatusFatalError:
		return Outcome{Reason: "program reported FatalError"}, true
	case st == StatusOK:
		if w.since.IsZero() {
			w.since = now
		}
		if now.Sub(w.since) >= w.length {
			return Outcome{Commit: true, Reason: "healthy for the steady window"}, true
		}
	default:
		w.since = time.Time{}
	}
	return Outcome{}, false
}
