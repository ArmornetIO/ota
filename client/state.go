package client

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/internal/stage"
	"github.com/ArmornetIO/ota/internal/swap"
)

// Fetched is a verified data artifact on disk.
type Fetched struct {
	// Dir is <StateDir>/data/<version>; it holds the artifact and its digest.
	Dir     string
	Path    string
	Version string
	// SHA256 is the digest the signed offer named and the download matched.
	SHA256 string
}

const (
	dataDir        = "data"
	dataFile       = "artifact"
	dataDigestFile = "artifact.sha256"
)

// makeCurrent places a verified download and records it as the running
// version. prev, the version it replaces, is kept for readers that opened it
// before the switch; older versions are removed.
func (c *Client) makeCurrent(next prepared, prev string) (Fetched, error) {
	version := next.version()
	f, err := c.place(next.staged, version, next.artifact.SHA256)
	if err != nil {
		_ = stage.Remove(next.staged)
		return Fetched{}, err
	}
	if err := c.endAttempt(next.offer.IssuedAt, version); err != nil {
		return Fetched{}, err
	}
	c.prune(version, prev)
	return f, nil
}

// currentData is the version an earlier Fetch made current, or a zero Fetched
// when nothing has been fetched yet.
func (c *Client) currentData(version string) (Fetched, error) {
	f, err := c.fetched(version)
	if errors.Is(err, fs.ErrNotExist) {
		return Fetched{}, nil
	}
	return f, err
}

// place moves a verified download into data/<version>/ by renaming a
// complete directory into place, so no reader sees half a version.
func (c *Client) place(staged, version, sha string) (Fetched, error) {
	root := filepath.Join(c.layout.StateDir, dataDir)
	dest := filepath.Join(root, version)
	tmp := dest + ".partial"
	if err := os.RemoveAll(tmp); err != nil {
		return Fetched{}, err
	}
	if err := os.MkdirAll(tmp, 0o750); err != nil {
		return Fetched{}, err
	}
	if err := os.Rename(staged, filepath.Join(tmp, dataFile)); err != nil {
		return Fetched{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, dataDigestFile), []byte(sha+"\n"), 0o600); err != nil {
		return Fetched{}, err
	}
	// Only a downgrade re-offers a version already on disk.
	if err := os.RemoveAll(dest); err != nil {
		return Fetched{}, err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return Fetched{}, err
	}
	return c.fetched(version)
}

func (c *Client) fetched(version string) (Fetched, error) {
	dir := filepath.Join(c.layout.StateDir, dataDir, version)
	b, err := os.ReadFile(filepath.Join(dir, dataDigestFile)) // #nosec G304 -- a file in the client's own state dir
	if err != nil {
		return Fetched{}, err
	}
	sha := string(b[:min(len(b), 64)])
	if !ota.ValidSHA256(sha) {
		return Fetched{}, fmt.Errorf("client: %s: invalid digest", filepath.Join(dir, dataDigestFile))
	}
	return Fetched{Dir: dir, Path: filepath.Join(dir, dataFile), Version: version, SHA256: sha}, nil
}

// prune keeps the new version and the one it replaced; a reader that opened
// the previous one before the switch still finds it.
func (c *Client) prune(keep ...string) {
	root := filepath.Join(c.layout.StateDir, dataDir)
	es, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range es {
		name := e.Name()
		kept := false
		for _, k := range keep {
			kept = kept || name == k
		}
		if !kept {
			_ = os.RemoveAll(filepath.Join(root, name))
		}
	}
}

// DataStateDir is where a data program fetched beside binary keeps its state
// and versions: next to the binary's own .ota directory, so one install holds
// both.
func DataStateDir(binary, program string) string {
	return filepath.Join(filepath.Dir(binary), ".ota", program)
}

// Current returns the version an earlier Fetch made current in stateDir,
// without a network call: what a reader loads at startup. fs.ErrNotExist
// means nothing has been fetched yet.
func Current(stateDir string) (Fetched, error) {
	st, err := swap.LoadState(swap.ForState("", stateDir))
	if err != nil {
		return Fetched{}, err
	}
	if st.RunningVersion == "" {
		return Fetched{}, fmt.Errorf("client: %s: %w", stateDir, fs.ErrNotExist)
	}
	return (&Client{layout: swap.ForState("", stateDir)}).fetched(st.RunningVersion)
}

// endAttempt records the end of an update attempt: the offer becomes the
// replay floor whichever way it ended, since a failed version must not be
// retried from the same offer, and any deferral of it is spent.
func (c *Client) endAttempt(issuedAt int64, running string) error {
	st, err := swap.LoadState(c.layout)
	if err != nil {
		return err
	}
	if issuedAt > st.LastOfferIssuedAt {
		st.LastOfferIssuedAt = issuedAt
	}
	st.RunningVersion = running
	st.DeferredUntil, st.DeferredOfferIssuedAt = 0, 0
	return swap.SaveState(c.layout, st)
}

func (c *Client) recordRunning() error {
	st, err := swap.LoadState(c.layout)
	if err != nil {
		return err
	}
	if st.RunningVersion == c.current.String() {
		return nil
	}
	st.RunningVersion = c.current.String()
	return swap.SaveState(c.layout, st)
}

// dataRunning is the version Fetch last made current; before the first fetch
// it is the version the host passed in.
func (c *Client) dataRunning(st swap.State) (ota.Version, error) {
	if st.RunningVersion == "" {
		return c.current, nil
	}
	v, err := ota.ParseVersion(st.RunningVersion)
	if err != nil {
		return ota.Version{}, fmt.Errorf("client: state: %w", err)
	}
	return v, nil
}

// deferredUntil reports whether an earlier run deferred this offer and the
// deferral has not ended.
func deferredUntil(st swap.State, issuedAt int64, now time.Time) (time.Time, bool) {
	until := time.UnixMilli(st.DeferredUntil)
	return until, st.DeferredOfferIssuedAt == issuedAt && now.Before(until)
}

// saveDeferral persists a deferral, so a later run, even in a new process,
// does not ask the host again before it ends.
func (c *Client) saveDeferral(st *swap.State, issuedAt int64, until time.Time) error {
	st.DeferredUntil, st.DeferredOfferIssuedAt = until.UnixMilli(), issuedAt
	return swap.SaveState(c.layout, *st)
}
