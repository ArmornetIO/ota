package client

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/ArmornetIO/ota"
)

// Watch checks for an update every interval, plus up to a sixth of it at
// random so a fleet started together does not check together, and whenever
// now fires (a server's "check now"), applying what the server offers. The
// first check comes after the random part alone, so a restarted process
// catches up soon. A check that applies an update with the default restarter
// does not return: the process is replaced. Watch returns when ctx ends.
func (c *Client) Watch(ctx context.Context, every time.Duration, now <-chan struct{}) {
	if every <= 0 {
		every = time.Hour
	}
	wait := jitter(every)
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-now:
			t.Stop()
		}
		wait = every + jitter(every)
		// Bounded by the interval, so a stalled server cannot hold the update
		// lock past the next check.
		cctx, cancel := context.WithTimeout(ctx, every)
		r, err := c.CheckAndUpdate(cctx)
		cancel()
		switch {
		case errors.Is(err, ota.ErrLocked):
			// An earlier update is still proving itself; the next check retries.
		case err != nil:
			c.log.WarnContext(ctx, "ota: scheduled check", "err", err)
		case !r.UpToDate && r.Version != "":
			c.log.InfoContext(ctx, "ota: scheduled check", "stage", r.Stage, "version", r.Version, "reason", r.Reason)
		}
	}
}

func jitter(every time.Duration) time.Duration {
	return time.Duration(rand.Int64N(int64(every)/6 + 1)) // #nosec G404 -- poll jitter, not a security decision
}
