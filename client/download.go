package client

import (
	"context"
	"errors"
	"io"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/stage"
	"github.com/ArmornetIO/ota/internal/testkit"
)

// download tries the server first, then each mirror in the offer. Every source
// is held to the same size and hash, so a mirror can only fail, never corrupt.
func (c *Client) download(ctx context.Context, a ota.Artifact, o ota.Offer) (string, error) {
	var errs []error
	for _, src := range c.sources(a) {
		path, err := stage.Download(ctx, c.layout.StateDir, a, src, c.progress(o.Version))
		if err == nil {
			testkit.KillAt("after-download")
			return path, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return "", errors.Join(errs...)
}

// sources lists where a can be fetched from, in the order to try them.
func (c *Client) sources(a ota.Artifact) []stage.Fetcher {
	fs := []stage.Fetcher{func(ctx context.Context, off int64) (io.ReadCloser, int64, error) {
		return c.opts.Transport.Fetch(ctx, a, off)
	}}
	for _, u := range a.URLs {
		fs = append(fs, func(ctx context.Context, off int64) (io.ReadCloser, int64, error) {
			return rangeGet(ctx, c.opts.MirrorClient.Do, u, off)
		})
	}
	return fs
}

// progress goes to OnEvent only: through emit, every chunk would also be
// logged and reported to the server.
func (c *Client) progress(version string) func(done, total int64) {
	return func(done, total int64) {
		c.emitEvent(ota.Event{Stage: ota.StageDownloading, Program: c.opts.Program, Version: version, Bytes: done, Total: total})
	}
}
