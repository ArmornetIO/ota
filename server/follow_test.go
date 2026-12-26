package server

import (
	"context"
	"testing"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

func TestFollowMovesTheStableRollout(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{Track: policy.Stable})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	if v, _ := h.check("g/c", "0.9.0"); v != "1.0.0" {
		t.Fatalf("after the first stable release: offered %q, want 1.0.0", v)
	}
	h.release("1.1.0", 2000, stable)
	h.ingest()
	if v, _ := h.check("g/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("after a newer stable release: offered %q, want 1.1.0", v)
	}

	// A production rollback re-signs 1.0.0 for stable, later: stable moves back.
	h.release("1.0.0", 3000, func(o *ota.Offer) { stable(o); downgrade(o) })
	h.ingest()
	if v, _ := h.check("g/c", "1.1.0"); v != "1.0.0" {
		t.Fatalf("after a rollback offer: offered %q, want 1.0.0", v)
	}

	// A channel-less downgrade offer (for pins) leaves the rollout alone.
	h.release("1.1.0", 4000, stable)
	h.ingest()
	h.release("1.0.0", 5000, downgrade)
	h.ingest()
	if v, _ := h.check("g/c", "1.0.0"); v != "1.1.0" {
		t.Fatalf("after a channel-less downgrade offer: offered %q, want 1.1.0", v)
	}

	// A halted rollout stays where it is.
	ros, _ := h.store.Rollouts(context.Background(), "app")
	ro := ros[0]
	ro.State = RolloutHalted
	_ = h.store.PutRollout(context.Background(), ro)
	h.release("1.2.0", 6000, stable)
	h.ingest()
	if v, _ := h.check("g/c", "1.0.0"); v != "" {
		t.Fatalf("while halted: offered %q, want nothing", v)
	}
	ros, _ = h.store.Rollouts(context.Background(), "app")
	if ros[0].Version != "1.1.0" || ros[0].State != RolloutHalted {
		t.Fatalf("halted rollout moved: %+v", ros[0])
	}
}
