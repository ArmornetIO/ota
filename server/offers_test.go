package server

import (
	"context"
	"errors"
	"github.com/ArmornetIO/ota/policy"
	"testing"
)

func TestSetPinAcceptsAStableSignedRelease(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	if err := h.s.SetPin(context.Background(), Pin{Program: "app", ClientID: "g/c", Version: "1.0.0"}); err != nil {
		t.Fatalf("pin to a stable-signed release: %v", err)
	}
	if err := h.s.SetPin(context.Background(), Pin{Program: "app", ClientID: "g/c", Version: "2.0.0"}); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("pin to an unknown release: err = %v", err)
	}
}
