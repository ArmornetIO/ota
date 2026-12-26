package server

import (
	"context"
	"testing"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

func TestInstallModes(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{Track: policy.Stable, Install: policy.Auto})
	h.release("1.0.0", 1000, stable)
	h.release("1.1.0", 2000, stable)
	h.ingest()

	if v, _ := h.check("g/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("default auto: offered %q, want 1.1.0", v)
	}

	h.set(policy.GroupScope("g"), policy.Settings{Install: policy.Manual})
	v, d := h.check("g/c", "1.0.0")
	if v != "" || d.waiting != "1.1.0" {
		t.Fatalf("manual: offered %q waiting %q, want nothing and 1.1.0 waiting", v, d.waiting)
	}
	if v, _ := h.check("other/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("another group under the default: offered %q, want 1.1.0", v)
	}

	// An agent override to auto moves only that agent.
	h.set(policy.ClientScope("g/fast"), policy.Settings{Install: policy.Auto})
	if v, _ := h.check("g/fast", "1.0.0"); v != "1.1.0" {
		t.Fatalf("client override auto: offered %q, want 1.1.0", v)
	}

	if err := h.s.Approve(context.Background(), "app", policy.GroupScope("g"), "1.1.0", "dana"); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.check("g/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("approved: offered %q, want 1.1.0", v)
	}

	h.set(policy.GroupScope("g"), policy.Settings{Install: policy.Security})
	h.release("1.2.0", 3000, security)
	h.ingest()
	if v, _ := h.check("g/c", "1.1.0"); v != "1.2.0" {
		t.Fatalf("security mode, security release: offered %q, want 1.2.0", v)
	}
	h.release("1.3.0", 4000, stable)
	h.ingest()
	if v, d := h.check("g/c", "1.2.0"); v != "" || d.waiting != "1.3.0" {
		t.Fatalf("security mode, ordinary release: offered %q waiting %q", v, d.waiting)
	}

	// Clearing the override returns the agent to its group's policy.
	if err := h.s.ClearPolicy(context.Background(), "app", policy.ClientScope("g/fast"), "dana"); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.check("g/fast", "1.2.0"); v != "" {
		t.Fatalf("override cleared: offered %q, want the group's hold", v)
	}

	cs, _ := h.s.PolicyChanges(context.Background(), "app", []string{policy.GroupScope("g")}, 0)
	if len(cs) != 3 || cs[0].To.Install != policy.Security || cs[1].Approved != "1.1.0" || cs[2].To.Install != policy.Manual || cs[0].By != "dana" {
		t.Fatalf("group history, newest first = %+v", cs)
	}
}

func TestPinBelowRunningWaitsForADowngradeOffer(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{Track: policy.Stable})
	h.release("1.0.0", 1000, stable)
	h.release("1.1.0", 2000, stable)
	h.ingest()
	h.set(policy.GroupScope("g"), policy.Settings{Track: policy.Pin, Version: "1.0.0"})

	v, d := h.check("g/c", "1.1.0")
	if v != "" || !d.needsDowngrade {
		t.Fatalf("pin below running: offered %q needsDowngrade %v", v, d.needsDowngrade)
	}
	if v, _ := h.check("g/new", "0.9.0"); v != "1.0.0" {
		t.Fatalf("pin above running: offered %q, want 1.0.0", v)
	}

	h.release("1.0.0", 3000, downgrade)
	h.ingest()
	v, d = h.check("g/c", "1.1.0")
	if v != "1.0.0" || !isDowngrade(*d.offer) {
		t.Fatalf("with a downgrade offer: offered %q", v)
	}
	if ok, _ := h.s.HasDowngradeOffer(context.Background(), "app", "1.0.0"); !ok {
		t.Fatal("HasDowngradeOffer = false")
	}
}

func TestBetaIsStableUntilABetaIsNewer(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{Track: policy.Beta})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	if v, d := h.check("g/c", "0.9.0"); v != "1.0.0" || d.channel != string(policy.Stable) {
		t.Fatalf("no beta: offered %q on %q, want stable's 1.0.0", v, d.channel)
	}
	h.release("1.1.0", 2000, func(o *ota.Offer) { o.Channels = []string{string(policy.Stable), string(policy.Beta)} })
	h.ingest()
	if err := h.s.SetRollout(context.Background(), Rollout{Program: "app", Channel: string(policy.Beta), Version: "1.1.0", Percent: 100}); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.check("g/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("beta newer than stable: offered %q, want 1.1.0", v)
	}
}
