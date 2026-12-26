package client

import (
	"context"
	stded "crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/verify"
	"github.com/ArmornetIO/ota/verify/ed25519"
)

// A signed offer can rotate the trust root; afterwards only the new
// keys are trusted, across restarts, and an older rotation cannot undo it.
func TestTrustRootRotation(t *testing.T) {
	e := newEnv(t)
	newPub, newPriv, _ := stded.GenerateKey(nil)
	root, _ := json.Marshal(ed25519.Root{Keys: []string{base64.StdEncoding.EncodeToString(newPub)}})

	commitVersion(t, e, "1.0.0", "1.1.0", e.now.Add(-time.Hour), func(o *ota.Offer) {
		o.TrustRootUpdate = &ota.TrustRootUpdate{Version: 2, Kind: ed25519.Kind, Root: root}
	})

	// The old key no longer works, even in a fresh client (a restart).
	e.publish("1.2.0", e.now, nil)
	if _, err := e.client("1.1.0", nil).CheckAndUpdate(context.Background()); !errors.Is(err, ota.ErrRefused) {
		t.Fatalf("offer under the retired key: %v", err)
	}
	// The new key does.
	e.key = newPriv
	e.publish("1.2.0", e.now.Add(time.Second), nil)
	if _, err := e.client("1.1.0", nil).CheckAndUpdate(context.Background()); err != nil {
		t.Fatalf("offer under the new key: %v", err)
	}
	// A wrapper hides Rotate; starting anyway would trust the retired key.
	v, _ := ed25519.New(e.pub)
	wrapped := struct{ verify.Verifier }{v}
	if _, err := New(WithProgram("app"), WithClientID("c1"), WithVersion("1.1.0"), WithBinaryPath(e.bin), WithTransport(e.tr), WithVerifier(wrapped)); err == nil {
		t.Fatal("client started on the retired key")
	}
}
