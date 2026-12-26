package client

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/health"
	"github.com/ArmornetIO/ota/lifecycle"
	"github.com/ArmornetIO/ota/restart"
	"github.com/ArmornetIO/ota/verify"
)

// Option configures a Client. WithProgram, WithClientID, WithVersion,
// WithTransport and WithVerifier are required. When an option is given twice
// the last one wins, so a host can append overrides to a shared list.
type Option func(*config)

type config struct {
	Program        string
	Channel        string
	ClientID       string
	CurrentVersion string
	BinaryPath     string
	StateDir       string
	Transport      Transport
	Verifier       verify.Verifier
	Restarter      restart.Restarter
	Health         health.Source
	Hooks          hooks
	OnEvent        func(ota.Event)
	Reporter       func(ctx context.Context, rs []ota.Report) error
	Logger         *slog.Logger
	MirrorClient   *http.Client
	ClockTolerance time.Duration
	SteadyWindow   time.Duration
	CommitDeadline time.Duration
	MaxAttempts    int
	HealthPoll     time.Duration
	EditChain      func(*lifecycle.Manager)
	Now            func() time.Time
}

// hooks are the points where the host takes part in an update. ota draws no
// UI; a host that wants a person to approve asks them inside BeforeApply.
type hooks struct {
	BeforeApply  func(ctx context.Context, o ota.Offer) ota.Decision
	Drain        func(ctx context.Context) error
	DrainTimeout time.Duration
	AfterApply   func(ctx context.Context, r Result)
	OnRollback   func(ctx context.Context, r Result)
}

// WithProgram names the program being updated. Required.
func WithProgram(name string) Option { return func(c *config) { c.Program = name } }

// WithClientID is the host's stable identifier for this installation; ota
// never invents one. Required.
func WithClientID(id string) Option { return func(c *config) { c.ClientID = id } }

// WithVersion is the version compiled into this binary. Required.
func WithVersion(v string) Option { return func(c *config) { c.CurrentVersion = v } }

// WithTransport is how the client reaches the update server. Required.
func WithTransport(t Transport) Option { return func(c *config) { c.Transport = t } }

// WithVerifier checks offer signatures. Required and without a default, so
// nothing ships unverified by omission.
func WithVerifier(v verify.Verifier) Option { return func(c *config) { c.Verifier = v } }

// WithChannel selects the release channel. Default "stable".
func WithChannel(name string) Option { return func(c *config) { c.Channel = name } }

// WithBinaryPath is the absolute path of the installed binary. Default
// os.Executable with symlinks resolved.
func WithBinaryPath(path string) Option { return func(c *config) { c.BinaryPath = path } }

// WithStateDir sets where the replay floor, lock and staged files live.
// Default <dir of binary>/.ota/<binary name>. Set it when the binary's
// directory changes between versions (side-by-side installs), so every
// version shares one replay floor and lock.
func WithStateDir(dir string) Option { return func(c *config) { c.StateDir = dir } }

// WithRestarter sets how a new version starts. Default restart.SelfExec, or
// restart.Child when the process was started by the resident launcher.
func WithRestarter(r restart.Restarter) Option { return func(c *config) { c.Restarter = r } }

// WithHealth sets what the health gate asks. Default health.CommitOnly: only
// an explicit Commit keeps the new version.
func WithHealth(s health.Source) Option { return func(c *config) { c.Health = s } }

// WithBeforeApply decides whether a verified offer is applied now, later, or
// never. Without it every accepted offer applies; WithBeforeApply(nil)
// removes one set earlier in the list.
func WithBeforeApply(f func(ctx context.Context, o ota.Offer) ota.Decision) Option {
	return func(c *config) { c.Hooks.BeforeApply = f }
}

// WithDrain shuts the program down gracefully before the swap. ctx carries
// the deadline (WithDrainTimeout); overrunning it abandons the attempt
// without swapping.
func WithDrain(f func(ctx context.Context) error) Option {
	return func(c *config) { c.Hooks.Drain = f }
}

// WithDrainTimeout bounds the drain step. Default 30s.
func WithDrainTimeout(d time.Duration) Option { return func(c *config) { c.Hooks.DrainTimeout = d } }

// WithAfterApply runs when a new version commits.
func WithAfterApply(f func(ctx context.Context, r Result)) Option {
	return func(c *config) { c.Hooks.AfterApply = f }
}

// WithOnRollback runs when a new version is rolled back.
func WithOnRollback(f func(ctx context.Context, r Result)) Option {
	return func(c *config) { c.Hooks.OnRollback = f }
}

// WithOnEvent receives every stage transition.
func WithOnEvent(f func(ota.Event)) Option { return func(c *config) { c.OnEvent = f } }

// WithReporter delivers progress reports instead of the Transport, for a host
// that sends them over its own channel. Undelivered reports are kept and
// retried either way.
func WithReporter(f func(ctx context.Context, rs []ota.Report) error) Option {
	return func(c *config) { c.Reporter = f }
}

// WithLogger sets the logger. Default slog.Default.
func WithLogger(l *slog.Logger) Option { return func(c *config) { c.Logger = l } }

// WithMirrorClient fetches artifact mirror URLs. Default http.DefaultClient.
func WithMirrorClient(h *http.Client) Option { return func(c *config) { c.MirrorClient = h } }

// WithClockTolerance is how far an offer's times may disagree with this
// machine's clock. Default 5m.
func WithClockTolerance(d time.Duration) Option { return func(c *config) { c.ClockTolerance = d } }

// WithSteadyWindow is how long a new version must stay healthy to commit.
// Default 30s.
func WithSteadyWindow(d time.Duration) Option { return func(c *config) { c.SteadyWindow = d } }

// WithCommitDeadline is how long a new version has to commit before it is
// rolled back. Default 5m.
func WithCommitDeadline(d time.Duration) Option { return func(c *config) { c.CommitDeadline = d } }

// WithMaxAttempts is how many starts an uncommitted version gets before it
// is treated as crash-looping and rolled back. Default 3.
func WithMaxAttempts(n int) Option { return func(c *config) { c.MaxAttempts = n } }

// WithHealthPoll is how often the health source is asked. Default 1s.
func WithHealthPoll(d time.Duration) Option { return func(c *config) { c.HealthPoll = d } }

// WithEditChain may insert, remove or reorder the named steps of an update
// (drain, swap, restart, and whatever the restarter adds) before they run.
func WithEditChain(f func(*lifecycle.Manager)) Option { return func(c *config) { c.EditChain = f } }

// WithClock replaces time.Now, for a host or test that controls the date.
func WithClock(now func() time.Time) Option { return func(c *config) { c.Now = now } }

func (c *config) validate() error {
	switch {
	case c.Program == "":
		return errors.New("client: WithProgram is required")
	case c.ClientID == "":
		return errors.New("client: WithClientID is required")
	case c.Transport == nil:
		return errors.New("client: WithTransport is required")
	case c.Verifier == nil:
		return errors.New("client: WithVerifier is required")
	}
	return nil
}

func (c *config) setDefaults() {
	if c.Channel == "" {
		c.Channel = "stable"
	}
	if c.Restarter == nil {
		c.Restarter = restart.SelfExec()
		if restart.UnderLauncher() {
			c.Restarter = restart.Child()
		}
	}
	if c.Health == nil {
		c.Health = health.CommitOnly()
	}
	if c.ClockTolerance == 0 {
		c.ClockTolerance = 5 * time.Minute
	}
	if c.SteadyWindow == 0 {
		c.SteadyWindow = 30 * time.Second
	}
	if c.CommitDeadline == 0 {
		c.CommitDeadline = 5 * time.Minute
	}
	if c.MaxAttempts == 0 {
		c.MaxAttempts = 3
	}
	if c.Hooks.DrainTimeout == 0 {
		c.Hooks.DrainTimeout = 30 * time.Second
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.MirrorClient == nil {
		c.MirrorClient = http.DefaultClient
	}
}
