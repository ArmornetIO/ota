package client

import (
	"context"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/swap"
)

// decide runs BeforeApply, honouring a deferral persisted by an earlier run so
// a one-shot invocation does not re-ask before the deferral ends.
func (c *Client) decide(ctx context.Context, o ota.Offer, st *swap.State) (Result, error) {
	if until, ok := deferredUntil(*st, o.IssuedAt, c.opts.Now()); ok {
		err := &ota.Declined{Action: ota.Defer, Until: until}
		return Result{Stage: ota.StageDeferred, Version: o.Version, Reason: err.Error()}, err
	}
	d := c.ask(ctx, o)
	if d.Action == ota.Apply {
		return Result{}, nil
	}
	if d.Action == ota.Defer {
		if err := c.saveDeferral(st, o.IssuedAt, d.Until); err != nil {
			return Result{}, err
		}
	}
	s, err := declined(d)
	c.emit(ctx, s, o.Version, o.IssuedAt, err)
	return Result{Stage: s, Version: o.Version, Reason: d.Reason}, err
}

// ask returns BeforeApply's decision; a host without the hook applies every
// offer that verified and was accepted.
func (c *Client) ask(ctx context.Context, o ota.Offer) ota.Decision {
	if c.opts.Hooks.BeforeApply == nil {
		return ota.ApplyNow()
	}
	return c.opts.Hooks.BeforeApply(ctx, o)
}

// declined is the stage and error for a decision other than Apply. An Action
// ota does not know refuses: the client fails closed.
func declined(d ota.Decision) (ota.Stage, error) {
	if d.Action == ota.Defer {
		return ota.StageDeferred, &ota.Declined{Action: ota.Defer, Until: d.Until, Reason: d.Reason}
	}
	return ota.StageRefused, &ota.Declined{Action: ota.Refuse, Reason: d.Reason}
}
