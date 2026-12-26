package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

// policyHarness follows stable, groups clients by the part of their id
// before "/", and records every Notify.
type policyHarness struct {
	*harness
	mu       sync.Mutex
	notified []string
}

func newPolicyHarness(t *testing.T, def policy.Settings) *policyHarness {
	t.Helper()
	ph := &policyHarness{}
	ph.harness = newHarnessWith(t, func(o *Options) {
		o.FollowChannels = []string{string(policy.Stable)}
		o.DefaultPolicy = def
		o.GroupOf = func(id string) string { g, _, _ := strings.Cut(id, "/"); return g }
		o.Notify = func(_ context.Context, scope string) {
			ph.mu.Lock()
			defer ph.mu.Unlock()
			ph.notified = append(ph.notified, scope)
		}
	})
	return ph
}

func stable(o *ota.Offer)    { o.Channels = []string{string(policy.Stable)} }
func security(o *ota.Offer)  { o.Channels, o.Security = []string{string(policy.Stable)}, true }
func downgrade(o *ota.Offer) { o.Downgrade = true }

// check is what client id running running gets: the offered version, or "",
// and the decision for the rest.
func (h *policyHarness) check(id, running string) (string, decision) {
	h.t.Helper()
	d, err := h.s.decide(context.Background(), ota.CheckRequest{Program: "app", ClientID: id, Channel: string(policy.Stable), RunningVersion: running})
	if err != nil {
		h.t.Fatal(err)
	}
	if d.offer == nil {
		return "", d
	}
	return d.version, d
}

func (h *policyHarness) set(scope string, st policy.Settings) {
	h.t.Helper()
	if _, err := h.s.SetPolicy(context.Background(), "app", scope, st, "dana"); err != nil {
		h.t.Fatal(err)
	}
}

func TestSetPolicyRefusesInvalid(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	ctx := context.Background()
	for _, st := range []policy.Settings{
		{Track: "nightly"},
		{Install: "sometimes"},
		{Track: policy.Stable, Version: "1.0.0"},
		{Track: policy.Pin},
	} {
		if _, err := h.s.SetPolicy(ctx, "app", policy.GroupScope("g"), st, "dana"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v, want ErrInvalid", st, err)
		}
	}
	if _, err := h.s.SetPolicy(ctx, "app", "org:g", policy.Settings{}, "dana"); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown scope kind: err = %v, want ErrInvalid", err)
	}
	if _, err := h.s.SetPolicy(ctx, "app", policy.GroupScope("g"), policy.Settings{Track: policy.Pin, Version: "9.9.9"}, "dana"); !errors.Is(err, ErrNoRelease) {
		t.Errorf("unsigned pin: err = %v, want ErrNoRelease", err)
	}
	if _, err := New(Options{Store: NewMemStore(), Blobs: FSBlobStore{Dir: t.TempDir()}, DefaultPolicy: policy.Settings{Track: policy.Pin, Version: "1.0.0"}}); err == nil {
		t.Error("a pinned default was accepted")
	}
}
