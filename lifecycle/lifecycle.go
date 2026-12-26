package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Hook is a startup/shutdown pair. Either field may be nil.
// Name is optional — when set it appears in all lifecycle log output for this hook.
type Hook struct {
	Name    string
	OnStart func(ctx context.Context) error
	OnStop  func(ctx context.Context) error
}

// Lifecycle collects ordered hooks. Agents and servers register hooks in their
// Create/New calls; the engine or runner drives Start/Stop.
type Lifecycle interface {
	Append(Hook)
}

// Aware is an optional extension for tools or components that need startup/shutdown.
// The caller checks via type assertion and registers the hook automatically.
type Aware interface {
	OnStart(ctx context.Context) error
	OnStop(ctx context.Context) error
}

// Manager is the concrete, engine-owned implementation of Lifecycle.
// Hooks start in append order and stop in reverse order.
// Every hook transition is logged automatically; callers do not need their own logging.
type Manager struct {
	// Log receives every hook transition. Default slog.Default.
	Log   *slog.Logger
	hooks []Hook
}

// Append adds h to the end of the chain: it starts last and stops first.
func (m *Manager) Append(h Hook) {
	m.hooks = append(m.hooks, h)
}

// Hooks returns a copy of the chain in start order, so a caller can inspect a
// default chain before deciding what to change without mutating it by accident.
func (m *Manager) Hooks() []Hook {
	return append([]Hook(nil), m.hooks...)
}

// Insert places h at index i, clamped to the ends of the chain. Chains built by
// a library are edited by adopters (a step before the swap, a step after the
// commit), and Append alone can only ever add to the end.
func (m *Manager) Insert(i int, h Hook) {
	i = max(0, min(i, len(m.hooks)))
	m.hooks = append(m.hooks[:i], append([]Hook{h}, m.hooks[i:]...)...)
}

// Index returns the position of the first hook with this name, or -1. Names
// are how adopters address steps; positions shift as other steps are added.
func (m *Manager) Index(name string) int {
	for i, h := range m.hooks {
		if h.Name == name {
			return i
		}
	}
	return -1
}

// Remove drops the first hook with this name and reports whether one existed.
func (m *Manager) Remove(name string) bool {
	i := m.Index(name)
	if i < 0 {
		return false
	}
	m.hooks = append(m.hooks[:i], m.hooks[i+1:]...)
	return true
}

// Start runs all OnStart hooks in registration order.
// On the first failure it rolls back already-started hooks in reverse and
// returns a *HookError naming the hook that failed.
func (m *Manager) Start(ctx context.Context) error {
	for i, h := range m.hooks {
		if h.OnStart == nil {
			continue
		}
		if err := m.run(ctx, PhaseStart, hookLabel(h, i), h.OnStart); err != nil {
			_ = m.stopUpTo(ctx, i-1)
			return err
		}
	}
	return nil
}

// Stop runs all OnStop hooks in reverse order.
// All hooks run regardless of errors; each failure is a *HookError, joined
// with errors.Join so errors.Is and errors.As reach every one.
func (m *Manager) Stop(ctx context.Context) error {
	return m.stopUpTo(ctx, len(m.hooks)-1)
}

func (m *Manager) stopUpTo(ctx context.Context, last int) error {
	var errs []error
	for i := last; i >= 0; i-- {
		h := m.hooks[i]
		if h.OnStop == nil {
			continue
		}
		if err := m.run(ctx, PhaseStop, hookLabel(h, i), h.OnStop); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// run calls one half of a hook, logs the transition around it, and wraps a
// failure in a HookError.
func (m *Manager) run(ctx context.Context, p Phase, name string, f func(context.Context) error) error {
	log := m.Log
	if log == nil {
		log = slog.Default()
	}
	doing, done := p.words()
	log.InfoContext(ctx, "lifecycle: "+doing, "hook", name)
	t := time.Now()
	if err := f(ctx); err != nil {
		log.ErrorContext(ctx, "lifecycle: "+string(p)+" failed", "hook", name, "err", err, "elapsed", time.Since(t))
		return &HookError{Hook: name, Phase: p, Err: err}
	}
	log.InfoContext(ctx, "lifecycle: "+done, "hook", name, "elapsed", time.Since(t))
	return nil
}

func hookLabel(h Hook, i int) string {
	if h.Name != "" {
		return h.Name
	}
	return fmt.Sprintf("hook[%d]", i)
}
