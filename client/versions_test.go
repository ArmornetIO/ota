package client

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/verify"
)

// The new binary must know its version at the boot that gates the update, so
// BeforeApply records it, keyed by the digest the signed offer gives it.
func TestBeforeApplyRecordsTheIncomingVersion(t *testing.T) {
	v := VersionsFor(filepath.Join(t.TempDir(), "app"), "app")
	o := ota.Offer{Version: "0.0.12", Artifacts: []ota.Artifact{
		{OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: "new"},
	}}
	if d := v.BeforeApply()(context.Background(), o); d.Action != ota.Apply {
		t.Fatalf("decision = %+v, want apply", d)
	}
	if got, err := v.Lookup("new"); err != nil || got != "0.0.12" {
		t.Fatalf("Lookup = %q, %v", got, err)
	}
	if _, err := v.Lookup("something-else"); !errors.Is(err, ErrUnknownBinary) {
		t.Fatalf("an unrecorded digest: err = %v, want ErrUnknownBinary", err)
	}
}

func TestRecordRefusesANonVersion(t *testing.T) {
	if err := VersionsFor(filepath.Join(t.TempDir(), "app"), "app").Record("d", "not-a-version"); err == nil {
		t.Fatal("recorded a malformed version")
	}
}

type checkOnly struct {
	Transport
	so *ota.SignedOffer
}

func (s checkOnly) Check(context.Context, ota.CheckRequest) (*ota.SignedOffer, error) {
	return s.so, nil
}

type stubVerifier struct{ err error }

func (s stubVerifier) Verify(context.Context, []byte, []byte) (verify.Identity, error) {
	return verify.Identity{}, s.err
}
func (stubVerifier) Kind() string { return "stub" }

// A fresh install is the offered release only if its digest is the one the
// signed offer names; anything else stays unidentified and never updates.
func TestIdentifyMatchesOnlyTheSignedDigest(t *testing.T) {
	stable := strings.Repeat("a", 64)
	offer, _ := json.Marshal(ota.Offer{
		Schema: ota.OfferSchema, Program: "app", Version: "0.0.11", IssuedAt: 1,
		Artifacts: []ota.Artifact{{OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: stable, Size: 1}},
	})
	tr := checkOnly{so: &ota.SignedOffer{Offer: offer}}
	ctx := context.Background()
	req := ota.CheckRequest{ClientID: "c", Program: "app", OS: runtime.GOOS, Arch: runtime.GOARCH, Channel: "stable", RunningVersion: "0.0.0"}

	v := VersionsFor(filepath.Join(t.TempDir(), "app"), "app")
	if got, err := Identify(ctx, tr, stubVerifier{}, req, stable, v); err != nil || got != "0.0.11" {
		t.Fatalf("Identify = %q, %v", got, err)
	}
	if got, err := v.Lookup(stable); err != nil || got != "0.0.11" {
		t.Fatalf("Identify did not record: %q, %v", got, err)
	}

	other := VersionsFor(filepath.Join(t.TempDir(), "app"), "app")
	if _, err := Identify(ctx, tr, stubVerifier{}, req, strings.Repeat("b", 64), other); !errors.Is(err, ErrUnknownBinary) {
		t.Fatalf("a different digest: err = %v, want ErrUnknownBinary", err)
	}
	if _, err := Identify(ctx, tr, stubVerifier{err: errors.New("bad sig")}, req, stable, other); !errors.Is(err, ErrUnknownBinary) {
		t.Fatalf("an unverified offer: err = %v, want ErrUnknownBinary", err)
	}
}

func TestCanReplaceNeedsAWritableDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := CanReplace(filepath.Join(dir, "app")); err != nil {
		t.Fatalf("writable dir: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if os.Getuid() == 0 {
		t.Skip("root writes through a read-only mode")
	}
	if err := CanReplace(filepath.Join(dir, "app")); err == nil {
		t.Fatal("read-only dir reported replaceable")
	}
}
