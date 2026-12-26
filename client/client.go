// Package client checks for, verifies and applies updates to the running
// program. Call Boot first thing in main, then CheckAndUpdate whenever the
// host decides to look for an update; ota schedules nothing itself.
package client

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/swap"
	"github.com/ArmornetIO/ota/verify"
)

// Result describes the outcome of CheckAndUpdate or of a health gate.
type Result struct {
	Stage    ota.Stage
	Version  string
	UpToDate bool
	Reason   string
}

// Client applies updates to one installed binary.
type Client struct {
	opts    config
	layout  swap.Layout
	current ota.Version
	log     *slog.Logger
	// verifier starts as Options.Verifier and changes only by an accepted,
	// verified trust-root rotation.
	verifier verify.Verifier

	commitOnce sync.Once
	committed  chan struct{}
}

// New applies opts, checks the required ones were given, and returns a Client.
func New(opts ...Option) (*Client, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	cur, err := ota.ParseVersion(cfg.CurrentVersion)
	if err != nil {
		return nil, fmt.Errorf("client: WithVersion: %w", err)
	}
	if cfg.BinaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("client: locate executable: %w", err)
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return nil, fmt.Errorf("client: resolve executable: %w", err)
		}
		cfg.BinaryPath = exe
	}
	if !filepath.IsAbs(cfg.BinaryPath) {
		return nil, errors.New("client: WithBinaryPath must be absolute")
	}
	cfg.setDefaults()
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	layout := swap.For(cfg.BinaryPath)
	if cfg.StateDir != "" {
		layout = swap.ForState(cfg.BinaryPath, cfg.StateDir)
	}
	c := &Client{
		opts:      cfg,
		layout:    layout,
		current:   cur,
		log:       log.With("component", "ota", "program", cfg.Program),
		committed: make(chan struct{}),
		verifier:  cfg.Verifier,
	}
	if err := c.loadRotatedVerifier(); err != nil {
		return nil, err
	}
	return c, nil
}

// Commit confirms the running version is healthy. With health.CommitOnly it
// is the only thing that keeps a new version; with other sources it commits
// early. Calling it when nothing is pending does nothing.
func (c *Client) Commit() {
	c.commitOnce.Do(func() { close(c.committed) })
}
