package client

import (
	"context"
	"fmt"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/swap"
)

// prepared is an offer that verified, was accepted and approved by the host,
// with its artifact downloaded and checked at staged.
type prepared struct {
	offer    ota.Offer
	artifact ota.Artifact
	staged   string
}

// version is the offer's version in canonical form, as state and paths record it.
func (p prepared) version() string { return p.offer.SemVer().String() }

// prepare is the half of an update that binaries and data share: check for an
// offer for running on goos/goarch, verify, accept and rotate it, ask the host,
// and download. Each step that ends the attempt is emitted; r.UpToDate means
// there is nothing to apply.
func (c *Client) prepare(ctx context.Context, st *swap.State, running ota.Version, goos, goarch string) (prepared, Result, error) {
	stop := func(s ota.Stage, o ota.Offer, err error) (prepared, Result, error) {
		r, err := c.fail(ctx, s, o.Version, o.IssuedAt, err)
		return prepared{}, r, err
	}
	upToDate := Result{UpToDate: true, Version: running.String()}
	so, err := c.check(ctx, *st, running, goos, goarch)
	if err != nil {
		return prepared{}, Result{}, err
	}
	if so == nil {
		return prepared{}, upToDate, nil
	}

	o, err := c.verify(ctx, *so)
	if err != nil {
		return stop(ota.StageRefused, ota.Offer{}, err)
	}
	c.emit(ctx, ota.StageOfferSeen, o.Version, o.IssuedAt, nil)

	acc := c.acceptance(*st)
	acc.goos, acc.goarch, acc.running = goos, goarch, running
	v, err := acc.accept(o)
	if err == nil {
		err = c.rotate(ctx, o)
	}
	if err != nil {
		return stop(ota.StageRefused, o, err)
	}
	if v.upToDate {
		return prepared{}, upToDate, nil
	}

	if r, err := c.decide(ctx, o, st); err != nil {
		return prepared{}, r, err
	}

	c.emit(ctx, ota.StageDownloading, o.Version, o.IssuedAt, nil)
	staged, err := c.download(ctx, v.artifact, o)
	if err != nil {
		return stop(ota.StageFailed, o, err)
	}
	c.emit(ctx, ota.StageVerified, o.Version, o.IssuedAt, nil)
	return prepared{offer: o, artifact: v.artifact, staged: staged}, Result{}, nil
}

// check asks the server for an offer newer than the replay floor; nil means none.
func (c *Client) check(ctx context.Context, st swap.State, running ota.Version, goos, goarch string) (*ota.SignedOffer, error) {
	return c.opts.Transport.Check(ctx, ota.CheckRequest{
		ClientID:          c.opts.ClientID,
		Program:           c.opts.Program,
		OS:                goos,
		Arch:              goarch,
		Channel:           c.opts.Channel,
		RunningVersion:    running.String(),
		LastOfferIssuedAt: st.LastOfferIssuedAt,
	})
}

// verify checks the signature over the exact bytes, then parses them. The
// order matters: nothing from the offer is read before it is trusted.
func (c *Client) verify(ctx context.Context, so ota.SignedOffer) (ota.Offer, error) {
	if so.Kind != c.verifier.Kind() {
		return ota.Offer{}, fmt.Errorf("%w: offer signed as %q, this client verifies %q", ota.ErrRefused, so.Kind, c.verifier.Kind())
	}
	id, err := c.verifier.Verify(ctx, so.Offer, so.Signature)
	if err != nil {
		return ota.Offer{}, fmt.Errorf("%w: signature: %w", ota.ErrRefused, err)
	}
	o, err := ota.ParseOffer(so.Offer)
	if err != nil {
		return ota.Offer{}, fmt.Errorf("%w: %w", ota.ErrRefused, err)
	}
	c.log.InfoContext(ctx, "ota: offer verified", "version", o.Version, "signer", id.Subject)
	return o, nil
}
