package client

import (
	"context"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/swap"
)

// AnyPlatform is the os and arch of an artifact that is the same everywhere:
// data, such as a model bundle, rather than a binary.
const AnyPlatform = "any"

// Fetch is CheckAndUpdate for a data program: the offer's artifact is
// os/arch "any", and applying it means putting it on disk, with no swap,
// restart or health gate. It is held to the same rules as a binary: the
// offer's signature, the replay floor, the artifact's size and hash.
//
// A new version is written beside the old and only then made current, so a
// failed or interrupted fetch leaves the previous version in place. The
// version before the new one is kept as well; older ones are removed.
func (c *Client) Fetch(ctx context.Context) (Fetched, error) {
	release, err := c.begin(ctx)
	if err != nil {
		return Fetched{}, err
	}
	defer release()

	st, err := swap.LoadState(c.layout)
	if err != nil {
		return Fetched{}, err
	}
	running, err := c.dataRunning(st)
	if err != nil {
		return Fetched{}, err
	}
	next, r, err := c.prepare(ctx, &st, running, AnyPlatform, AnyPlatform)
	if err != nil {
		return Fetched{}, err
	}
	if r.UpToDate {
		return c.currentData(running.String())
	}
	f, err := c.makeCurrent(next, running.String())
	if err != nil {
		c.emit(ctx, ota.StageFailed, next.version(), next.offer.IssuedAt, err)
		return Fetched{}, err
	}
	c.emit(ctx, ota.StageCommitted, f.Version, next.offer.IssuedAt, nil)
	return f, nil
}
