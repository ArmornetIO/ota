package server

import (
	"context"
	"github.com/ArmornetIO/ota/policy"
	"testing"
)

func TestStatuses(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{Track: policy.Stable, Install: policy.Manual})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	_ = h.store.TouchClient(context.Background(), ClientRecord{ClientID: "g/c", Program: "app", Channel: string(policy.Stable), RunningVersion: "0.9.0"})
	st, err := h.s.Statuses(context.Background(), "app", []string{"g/c", "g/never"})
	if err != nil {
		t.Fatal(err)
	}
	if st[0].Client == nil || st[0].Waiting != "1.0.0" || st[0].Offered != "" || st[0].Policy.InstallFrom != policy.FromDefault {
		t.Fatalf("checked client = %+v", st[0])
	}
	if st[1].Client != nil || st[1].ClientID != "g/never" {
		t.Fatalf("never-checked client = %+v", st[1])
	}
}
