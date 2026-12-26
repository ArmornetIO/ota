package client

import (
	"context"
	"fmt"
	"runtime"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/stage"
	"github.com/ArmornetIO/ota/internal/swap"
	"github.com/ArmornetIO/ota/internal/testkit"
	"github.com/ArmornetIO/ota/lifecycle"
	"github.com/ArmornetIO/ota/restart"
)

// CheckAndUpdate asks for an offer and, if one verifies and is accepted,
// downloads, verifies, swaps and restarts. With the default SelfExec
// restarter it does not return when the update is applied: the process is
// replaced by the new version, whose Boot runs the health gate.
//
// ctx is the only deadline: give it one, or a server that stops sending holds
// the update lock until the process exits.
func (c *Client) CheckAndUpdate(ctx context.Context) (Result, error) {
	release, err := c.begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer release()

	if p, err := swap.LoadPending(c.layout); err != nil {
		return Result{}, err
	} else if p != nil {
		return Result{}, fmt.Errorf("%w: version %s is awaiting its health gate", ota.ErrLocked, p.Version)
	}

	st, err := swap.LoadState(c.layout)
	if err != nil {
		return Result{}, err
	}
	next, r, err := c.prepare(ctx, &st, c.current, runtime.GOOS, runtime.GOARCH)
	if err != nil || r.UpToDate {
		return r, err
	}
	o, path := next.offer, next.staged

	// The replay floor moves when the attempt ends (commit or rollback), not
	// here: a crash before the swap lands must leave this offer acceptable, or
	// the machine would refuse its own interrupted update as a replay. While
	// the attempt is pending, CheckAndUpdate refuses to start, so nothing can
	// be replayed in between.
	pending := swap.Pending{
		Version:       next.version(),
		PrevVersion:   c.current.String(),
		OfferIssuedAt: o.IssuedAt,
		SHA256:        next.artifact.SHA256,
		Deadline:      c.opts.Now().Add(c.opts.CommitDeadline).UnixMilli(),
	}
	// installed decides whether a failed chain is a rollback of a real swap or
	// a failure (such as a drain timeout) that changed nothing on disk.
	installed := false
	plan := restart.Plan{
		Binary:   c.layout.Binary,
		StateDir: c.layout.StateDir,
		Version:  pending.Version,
		Install: func() error {
			if err := swap.Install(c.layout, path, pending); err != nil {
				return err
			}
			installed = true
			c.emit(ctx, ota.StageInstalled, pending.Version, pending.OfferIssuedAt, nil)
			return nil
		},
		Restore: func() error { return swap.Restore(c.layout) },
		BeforeRestart: func() {
			testkit.KillAt("before-restart")
			release()
		},
		DeferGate: func() error {
			pending.Deadline = 0
			return swap.SavePending(c.layout, pending)
		},
		Staged: path,
		Commit: func() error {
			if err := c.endAttempt(pending.OfferIssuedAt, pending.Version); err != nil {
				return err
			}
			c.emit(ctx, ota.StageCommitted, pending.Version, pending.OfferIssuedAt, nil)
			return nil
		},
	}
	if err := c.chain(plan).Start(ctx); err != nil {
		if !installed {
			_ = stage.Remove(path)
			return c.fail(ctx, ota.StageFailed, pending.Version, pending.OfferIssuedAt, err)
		}
		err = fmt.Errorf("%w: %w", ota.ErrRolledBack, err)
		return c.fail(ctx, ota.StageRolledBack, pending.Version, pending.OfferIssuedAt, err)
	}
	return Result{Stage: ota.StageInstalled, Version: pending.Version}, nil
}

// StepDrain names the host's drain step in the update chain.
const StepDrain = "drain"

// chain orders an update's steps: the host's drain, the restarter's own steps,
// then whatever EditChain changes.
func (c *Client) chain(plan restart.Plan) *lifecycle.Manager {
	chain := lifecycle.Manager{Log: c.log}
	if c.opts.Hooks.Drain != nil {
		chain.Append(lifecycle.Hook{Name: StepDrain, OnStart: c.drain})
	}
	for _, h := range c.opts.Restarter.Chain(plan) {
		chain.Append(h)
	}
	if c.opts.EditChain != nil {
		c.opts.EditChain(&chain)
	}
	return &chain
}

func (c *Client) drain(ctx context.Context) error {
	if c.opts.Hooks.Drain == nil {
		return nil
	}
	dctx, cancel := context.WithTimeout(ctx, c.opts.Hooks.DrainTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.opts.Hooks.Drain(dctx) }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("client: drain: %w", err)
		}
		return nil
	case <-dctx.Done():
		return ota.ErrDrainTimeout
	}
}
