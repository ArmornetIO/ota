package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/verify"
)

// ErrUnknownBinary reports a binary no signed release names, such as a
// developer's build. It must not update itself: treating it as 0.0.0 would
// replace that build with the latest release.
var ErrUnknownBinary = errors.New("client: this build is not a known release; only release builds update")

// Versions is for programs whose binaries carry no version: a build made once,
// before any release names it. A binary knows which release it is by its own
// sha256, looked up in a file beside it that maps binary digests to the
// versions signed offers gave them. BeforeApply writes the incoming binary's
// entry before the swap, so the new binary knows itself at the boot that gates
// the update.
type Versions struct{ path string }

// VersionsFor is the digest→version map for program's binary at bin, kept in
// the .ota directory beside it.
func VersionsFor(bin, program string) Versions {
	return Versions{path: filepath.Join(filepath.Dir(bin), ".ota", program+"-versions.json")}
}

func (v Versions) read() (map[string]string, error) {
	b, err := os.ReadFile(v.path) // #nosec G304 -- a file beside the program's own binary
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("client: %s: %w", v.path, err)
	}
	return m, nil
}

// Lookup is the release the binary with this digest was recorded as, or
// ErrUnknownBinary.
func (v Versions) Lookup(digest string) (string, error) {
	m, err := v.read()
	if err != nil {
		return "", err
	}
	version, ok := m[digest]
	if !ok {
		return "", ErrUnknownBinary
	}
	if _, err := ota.ParseVersion(version); err != nil {
		return "", fmt.Errorf("client: recorded version %q: %w", version, err)
	}
	return version, nil
}

// Record remembers that the binary with this digest is version. The write is
// a rename, so a crash leaves the old map or the new one, never half.
func (v Versions) Record(digest, version string) error {
	if _, err := ota.ParseVersion(version); err != nil {
		return fmt.Errorf("client: offer version %q: %w", version, err)
	}
	m, err := v.read()
	if err != nil {
		return err
	}
	if m[digest] == version {
		return nil
	}
	m[digest] = version
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(v.path), 0o750); err != nil {
		return err
	}
	tmp := v.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, v.path)
}

// BeforeApply is a WithBeforeApply hook that records the incoming binary's
// version before the swap. If it cannot be written, the update waits: a binary
// that does not know its version would fail its own commit gate and be rolled
// back.
func (v Versions) BeforeApply() func(context.Context, ota.Offer) ota.Decision {
	return func(_ context.Context, o ota.Offer) ota.Decision {
		a, ok := o.ArtifactFor(runtime.GOOS, runtime.GOARCH)
		if !ok {
			return ota.ApplyNow() // the client refuses an offer with no artifact for us
		}
		if err := v.Record(a.SHA256, o.Version); err != nil {
			return ota.DeferUntil(time.Now().Add(time.Hour), "cannot record the new version: "+err.Error())
		}
		return ota.ApplyNow()
	}
}

// Identify covers a fresh install, which has no map yet. If whoever installed
// it handed out the release req's channel currently offers, the binary is that
// release when its digest is the one the verified offer names for this
// platform; Identify records it and returns the version. Anything else — a
// developer's build, an install from another channel, an offer that does not
// verify — is ErrUnknownBinary, so it never replaces itself.
func Identify(ctx context.Context, tr Transport, ver verify.Verifier, req ota.CheckRequest, digest string, v Versions) (string, error) {
	so, err := tr.Check(ctx, req)
	if err != nil || so == nil {
		return "", ErrUnknownBinary
	}
	if _, err := ver.Verify(ctx, so.Offer, so.Signature); err != nil {
		return "", ErrUnknownBinary
	}
	o, err := ota.ParseOffer(so.Offer)
	if err != nil {
		return "", ErrUnknownBinary
	}
	a, ok := o.ArtifactFor(runtime.GOOS, runtime.GOARCH)
	if !ok || a.SHA256 != digest {
		return "", ErrUnknownBinary
	}
	if err := v.Record(digest, o.Version); err != nil {
		return "", err
	}
	return o.Version, nil
}

// SHA256File is the hex sha256 of the file at path, the digest Versions keys on.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- the program's own binary
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// CanReplace reports why the binary at bin cannot be updated in place, or nil.
// The new version is written beside the running one, so a read-only install
// (a hardened container, a package manager's tree) can never update; a host
// that watched anyway would only report failures.
func CanReplace(bin string) error {
	probe, err := os.CreateTemp(filepath.Dir(bin), ".ota-probe-*")
	if err != nil {
		return fmt.Errorf("client: %s is not writable: %w", filepath.Dir(bin), err)
	}
	_ = probe.Close()
	return os.Remove(probe.Name())
}
