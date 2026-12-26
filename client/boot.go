package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/health"
	"github.com/ArmornetIO/ota/internal/stage"
	"github.com/ArmornetIO/ota/internal/swap"
	"github.com/ArmornetIO/ota/internal/testkit"
)

// BootResult reports what Boot found.
type BootResult struct {
	// Gate delivers the health gate's outcome when this start is an
	// uncommitted new version; nil otherwise.
	Gate <-chan Result
}

// Boot finishes whatever an earlier run left: it repairs an interrupted swap,
// rolls back a version that crash-looped or missed its deadline, starts the
// health gate for a version on its first starts, and sweeps temp files from
// crashed runs. Call it before the program does real work.
//
// If Boot rolls back, it relaunches the previous binary and does not return
// on success.
func (c *Client) Boot(ctx context.Context) (BootResult, error) {
	release, err := c.begin(ctx)
	if errors.Is(err, ota.ErrLocked) {
		// Another updater is mid-operation; it finishes what it started.
		c.log.InfoContext(ctx, "ota: boot maintenance skipped, lock held elsewhere")
		return BootResult{}, nil
	}
	if err != nil {
		return BootResult{}, err
	}
	defer release()

	if repaired, err := swap.Repair(c.layout); err != nil {
		return BootResult{}, err
	} else if repaired {
		c.emit(ctx, ota.StageRolledBack, c.current.String(), 0, errors.New("interrupted swap repaired"))
	}

	p, err := swap.LoadPending(c.layout)
	if err != nil {
		return BootResult{}, err
	}
	if p == nil {
		swap.Clean(c.layout)
		_ = stage.Sweep(c.layout.StateDir, stage.Partial(c.layout.StateDir))
		return BootResult{}, c.recordRunning()
	}

	if p.Version != c.current.String() {
		// The record names a version this binary is not: the swap was undone
		// by another path. Nothing to gate.
		_ = swap.Commit(c.layout)
		return BootResult{}, c.recordRunning()
	}

	if p.Expired(c.opts.Now()) || p.Attempt >= c.opts.MaxAttempts {
		reason := fmt.Sprintf("version %s did not commit within %d starts or before its deadline", p.Version, p.Attempt)
		release()
		return BootResult{}, c.rollback(ctx, *p, reason)
	}

	p.Attempt++
	if p.Deadline == 0 {
		p.Deadline = c.opts.Now().Add(c.opts.CommitDeadline).UnixMilli()
	}
	if err := swap.SavePending(c.layout, *p); err != nil {
		return BootResult{}, err
	}
	release()

	out := make(chan Result, 1)
	go c.runGate(ctx, *p, out)
	return BootResult{Gate: out}, nil
}

func (c *Client) runGate(ctx context.Context, p swap.Pending, out chan<- Result) {
	testkit.KillAt("in-gate")
	g := health.Gate{
		Source:       c.opts.Health,
		SteadyWindow: c.opts.SteadyWindow,
		Deadline:     time.UnixMilli(p.Deadline),
		Poll:         c.opts.HealthPoll,
		Committed:    c.committed,
		Now:          c.opts.Now,
	}
	o := g.Run(ctx)
	lock, err := c.waitLock(ctx)
	if err != nil {
		out <- Result{Stage: ota.StageFailed, Version: p.Version, Reason: err.Error()}
		return
	}
	if !o.Commit {
		lock.Release()
		err := c.rollback(ctx, p, o.Reason)
		out <- Result{Stage: ota.StageRolledBack, Version: p.Version, Reason: fmt.Sprint(err)}
		return
	}
	defer lock.Release()
	testkit.KillAt("before-commit")
	if err := c.endAttempt(p.OfferIssuedAt, p.Version); err != nil {
		out <- Result{Stage: ota.StageFailed, Version: p.Version, Reason: err.Error()}
		return
	}
	if err := swap.Commit(c.layout); err != nil {
		out <- Result{Stage: ota.StageFailed, Version: p.Version, Reason: err.Error()}
		return
	}
	c.emit(ctx, ota.StageCommitted, p.Version, p.OfferIssuedAt, nil)
	r := Result{Stage: ota.StageCommitted, Version: p.Version, Reason: o.Reason}
	if c.opts.Hooks.AfterApply != nil {
		c.opts.Hooks.AfterApply(ctx, r)
	}
	out <- r
}

// rollback restores the previous binary and relaunches it.
func (c *Client) rollback(ctx context.Context, p swap.Pending, reason string) error {
	if err := c.restore(ctx, p); err != nil {
		return fmt.Errorf("client: rollback: %w", err)
	}
	err := fmt.Errorf("%w: %s", ota.ErrRolledBack, reason)
	c.emit(ctx, ota.StageRolledBack, p.Version, p.OfferIssuedAt, err)
	if c.opts.Hooks.OnRollback != nil {
		c.opts.Hooks.OnRollback(ctx, Result{Stage: ota.StageRolledBack, Version: p.Version, Reason: reason})
	}
	if rerr := c.opts.Restarter.Relaunch(c.layout.Binary); rerr != nil {
		return errors.Join(err, rerr)
	}
	return err
}

// restore puts the previous binary back under the lock, which it releases
// before rollback relaunches. State first: a crash after it but before the
// restore leaves a pending record that the next Boot rolls back again, with
// the floor already set.
func (c *Client) restore(ctx context.Context, p swap.Pending) error {
	lock, err := c.waitLock(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := c.endAttempt(p.OfferIssuedAt, p.PrevVersion); err != nil {
		return err
	}
	return swap.Restore(c.layout)
}
