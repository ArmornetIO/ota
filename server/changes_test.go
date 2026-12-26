package server

import (
	"context"
	"github.com/ArmornetIO/ota/policy"
	"strings"
	"testing"
)

func TestNotifyScopes(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	h.ingest() // nothing new: no notice
	h.set(policy.GroupScope("g"), policy.Settings{Install: policy.Manual})
	_ = h.s.Approve(context.Background(), "app", policy.ClientScope("g/c"), "1.0.0", "dana")
	h.mu.Lock()
	defer h.mu.Unlock()
	want := []string{"", policy.GroupScope("g"), policy.ClientScope("g/c")}
	if strings.Join(h.notified, ",") != strings.Join(want, ",") {
		t.Fatalf("notified %q, want %q", h.notified, want)
	}
}
