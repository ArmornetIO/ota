package client

import (
	"context"

	"github.com/ArmornetIO/ota"
)

func (c *Client) emit(ctx context.Context, s ota.Stage, version string, issuedAt int64, err error) {
	e := ota.Event{Stage: s, Program: c.opts.Program, Version: version, Err: err, At: c.opts.Now()}
	c.emitEvent(e)
	if err != nil {
		c.log.WarnContext(ctx, "ota: "+string(s), "version", version, "err", err)
	} else {
		c.log.InfoContext(ctx, "ota: "+string(s), "version", version)
	}
	if !s.Reported() {
		return
	}
	r := ota.Report{
		ClientID: c.opts.ClientID, Program: c.opts.Program, Version: version,
		OfferIssuedAt: issuedAt, Stage: s, At: e.At.UnixMilli(),
	}
	if err != nil {
		r.Error = err.Error()
	}
	c.deliver(ctx, []ota.Report{r})
}

// fail emits the stage that ended an update and returns it as the update's
// result, so the host's Result and its event stream never disagree.
func (c *Client) fail(ctx context.Context, s ota.Stage, version string, issuedAt int64, err error) (Result, error) {
	c.emit(ctx, s, version, issuedAt, err)
	return Result{Stage: s, Version: version, Reason: err.Error()}, err
}

func (c *Client) emitEvent(e ota.Event) {
	if e.At.IsZero() {
		e.At = c.opts.Now()
	}
	if c.opts.OnEvent != nil {
		c.opts.OnEvent(e)
	}
}
