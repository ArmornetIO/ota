package client

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/stage"
)

// begin takes the update lock and delivers reports an earlier run could not.
// release may be called more than once, so a caller can hand the lock back
// early (before a relaunch) and still defer it.
func (c *Client) begin(ctx context.Context) (release func(), err error) {
	lock, err := stage.Acquire(c.layout.StateDir)
	if err != nil {
		return nil, err
	}
	c.flushOutbox(ctx)
	return sync.OnceFunc(lock.Release), nil
}

// waitLock takes the lock, waiting briefly: at the end of a gate the only
// other holder is a short maintenance step.
func (c *Client) waitLock(ctx context.Context) (*stage.Lock, error) {
	for i := 0; ; i++ {
		l, err := stage.Acquire(c.layout.StateDir)
		if !errors.Is(err, ota.ErrLocked) || i >= 100 {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
