package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/verify"
)

// LatestTag names no release: a Mirror on it follows the newest release the
// Source lists.
const LatestTag = "latest"

// checksumsAsset is the signed manifest a Mirror reads.
const checksumsAsset = "checksums.txt"

// maxChecksumsBytes bounds the manifest read. checksums.txt is a handful of
// lines; anything near this is not one.
const maxChecksumsBytes = 64 << 10

// Mirror serves one release's archives by asset name, for install endpoints
// that cannot redirect to a private repo. Only names in the release's signed
// checksums.txt resolve, and their bytes land in the BlobStore on first request.
type Mirror struct {
	tag      string
	src      Source
	blobs    BlobStore
	verifier verify.Verifier
	log      *slog.Logger
	// on gates Serve; set by SetSwitch. Nil serves.
	on func(context.Context) bool

	mu sync.RWMutex
	// digests maps an archive's asset name to its verified sha256. It is the
	// name→digest resolution install downloads need: a caller asks for a
	// platform, never a hash.
	digests map[string]string
	// assets holds the upstream handle for each name, so a cache miss can be
	// filled without re-reading the release listing.
	assets   map[string]Asset
	syncedAt time.Time

	// fetching serialises concurrent misses for the same digest, so two
	// simultaneous installs of one platform do not both pull ~50MB.
	fetchMu  sync.Mutex
	fetching map[string]chan struct{}
}

// NewMirror builds a Mirror of tag. blobs may be the same store offers use.
// v decides whose checksums.txt signature it accepts.
func NewMirror(tag string, src Source, blobs BlobStore, v verify.Verifier, log *slog.Logger) (*Mirror, error) {
	if tag == "" || src == nil || blobs == nil || v == nil {
		return nil, errors.New("server: a mirror needs a source, a blob store and a verifier")
	}
	return &Mirror{
		tag: tag, src: src, blobs: blobs, verifier: v, log: log,
		digests:  map[string]string{},
		assets:   map[string]Asset{},
		fetching: map[string]chan struct{}{},
	}, nil
}

// SyncResult summarises one intake pass. Artifacts are counted as indexed, not
// downloaded: Sync reads only the signed manifest, and the bytes are pulled on
// first request.
type SyncResult struct {
	Indexed int `json:"indexed"`
}

// SetSwitch gates Serve on a runtime check, so a host can turn installs off
// without rebuilding the mirror. Call it before serving.
func (d *Mirror) SetSwitch(on func(context.Context) bool) { d.on = on }

// Digest resolves an asset name to its verified sha256.
func (d *Mirror) Digest(name string) (string, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	sum, ok := d.digests[name]
	return sum, ok
}

// Serve writes one artifact to an HTTP response, reporting whether it had
// it. A false return means "no verified bytes for this name", never "failed":
// the caller falls back to the release redirect.
//
// It leaves through ServeBlob, the same path as the artifact route, so ETag,
// Range resume and compression behave alike: an agent names a digest it was
// offered, an installer names a platform, and only the addressing differs.
//
// The lazy fetch lives in Open, so a cache miss is filled before the blob store
// is asked to stream it.
func (d *Mirror) Serve(w http.ResponseWriter, r *http.Request, name string, header map[string]string) bool {
	// Switched off answers "no verified bytes", so the caller falls back to
	// the release redirect.
	if d.on != nil && !d.on(r.Context()) {
		return false
	}
	sum, ok := d.Digest(name)
	if !ok {
		return false
	}
	// Fill the cache first: ServeBlob reads the blob store directly, and a miss
	// there is a 404 rather than a fetch.
	rc, _, err := d.Open(r.Context(), name)
	if err != nil {
		d.log.WarnContext(r.Context(), "ota: install artifact unavailable", "asset", name, "err", err)
		return false
	}
	_ = rc.Close()

	ServeBlob(w, r, d.blobs, sum, BlobOptions{Name: name, Header: header, Log: d.log})
	return true
}

// Open streams an artifact by asset name, fetching it on a miss.
//
// It resolves through Digest, so a name can only ever reach bytes that hashed
// to what the signed manifest said. Fetching lazily rather than at sync is what
// lets the cache be smaller than the full platform set: an eager sync into a
// bounded cache evicts and re-downloads on every tick forever, and in practice
// almost every install asks for one platform.
func (d *Mirror) Open(ctx context.Context, name string) (io.ReadSeekCloser, time.Time, error) {
	sum, ok := d.Digest(name)
	if !ok {
		return nil, time.Time{}, ErrNotFound
	}
	if rc, mod, err := d.blobs.Open(ctx, sum); err == nil {
		return rc, mod, nil
	}
	if err := d.fetch(ctx, name, sum); err != nil {
		return nil, time.Time{}, err
	}
	return d.blobs.Open(ctx, sum)
}

// fetch pulls one artifact into the blob store, with concurrent callers for the
// same digest waiting on the first rather than each pulling their own copy.
func (d *Mirror) fetch(ctx context.Context, name, sum string) error {
	d.fetchMu.Lock()
	if wait, busy := d.fetching[sum]; busy {
		d.fetchMu.Unlock()
		select {
		case <-wait:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan struct{})
	d.fetching[sum] = done
	d.fetchMu.Unlock()

	defer func() {
		d.fetchMu.Lock()
		delete(d.fetching, sum)
		d.fetchMu.Unlock()
		close(done)
	}()

	d.mu.RLock()
	asset, ok := d.assets[name]
	d.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	if _, err := d.store(ctx, asset, sum); err != nil {
		d.log.WarnContext(ctx, "ota: install artifact rejected", "asset", name, "err", err)
		return err
	}
	return nil
}

// Tag is the release this mirror follows.
func (d *Mirror) Tag() string { return d.tag }

// SyncedAt reports when the index was last refreshed, zero if never.
func (d *Mirror) SyncedAt() time.Time {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.syncedAt
}

// Sync re-reads the release's signed manifest and rebuilds the name→digest
// index. It downloads no artifacts; Open does that on first request.
//
// "latest" moves with every release, so the manifest is re-read each pass and
// the index rebuilt. Blobs are keyed by digest, so bytes from a previous
// release stay valid for anything already reading them.
func (d *Mirror) Sync(ctx context.Context) (SyncResult, error) {
	var res SyncResult
	rel, err := d.release(ctx)
	if err != nil {
		return res, err
	}
	byName := map[string]Asset{}
	for _, a := range rel.Assets {
		byName[a.Name] = a
	}
	sums, err := d.verifiedChecksums(ctx, byName)
	if err != nil {
		return res, err
	}

	next := make(map[string]string, len(sums))
	nextAssets := make(map[string]Asset, len(sums))
	for name, sum := range sums {
		asset, ok := byName[name]
		if !ok {
			// Named in the manifest but absent from the release: nothing to
			// serve, and not an error worth failing the whole pass over.
			continue
		}
		next[name] = sum
		nextAssets[name] = asset
		res.Indexed++
	}

	d.mu.Lock()
	d.digests = next
	d.assets = nextAssets
	d.syncedAt = time.Now()
	d.mu.Unlock()
	return res, nil
}

func (d *Mirror) release(ctx context.Context) (SourceRelease, error) {
	rels, err := d.src.Releases(ctx)
	if err != nil {
		return SourceRelease{}, fmt.Errorf("server: list releases: %w", err)
	}
	for _, r := range rels {
		// Sources list newest first; a host that wants stable-only for latest
		// gives it a source that skips prereleases.
		// ponytail: newest-created, not a promoted tag; after a rollback
		// installs get the newer release until the next one ships.
		if r.Tag == d.tag || d.tag == LatestTag {
			return r, nil
		}
	}
	return SourceRelease{}, fmt.Errorf("server: no %q release", d.tag)
}

// verifiedChecksums returns name→sha256 from checksums.txt, but only after its
// signature passes the mirror's verifier. Parsing before verifying would let an
// unsigned manifest decide which bytes we go and fetch.
func (d *Mirror) verifiedChecksums(ctx context.Context, byName map[string]Asset) (map[string]string, error) {
	manifest, ok := byName[checksumsAsset]
	if !ok {
		return nil, fmt.Errorf("server: no %s in the %s release", checksumsAsset, d.tag)
	}
	sigName := checksumsAsset + ".sigstore.json"
	sig, ok := byName[sigName]
	if !ok {
		return nil, fmt.Errorf("server: no %s beside the manifest", sigName)
	}
	payload, err := readLimited(ctx, manifest)
	if err != nil {
		return nil, err
	}
	bundle, err := readLimited(ctx, sig)
	if err != nil {
		return nil, err
	}
	if _, err := d.verifier.Verify(ctx, payload, bundle); err != nil {
		return nil, fmt.Errorf("server: %s signature: %w", checksumsAsset, err)
	}
	return parseChecksums(payload)
}

// store copies one artifact into the blob store unless it is already there.
// Blobs.Put hashes what it reads and refuses bytes that do not match, so a
// wrong or truncated asset is rejected rather than stored.
func (d *Mirror) store(ctx context.Context, a Asset, sum string) (bool, error) {
	if rc, _, err := d.blobs.Open(ctx, sum); err == nil {
		_ = rc.Close()
		return false, nil
	}
	rc, err := a.Open(ctx)
	if err != nil {
		return false, err
	}
	defer rc.Close()
	// LimitReader at size+1 so an asset longer than declared fails the hash
	// check instead of streaming without bound.
	if err := d.blobs.Put(ctx, sum, io.LimitReader(rc, a.Size+1)); err != nil {
		return false, err
	}
	return true, nil
}

func readLimited(ctx context.Context, a Asset) ([]byte, error) {
	rc, err := a.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxChecksumsBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxChecksumsBytes {
		return nil, fmt.Errorf("server: %s is larger than %d bytes", a.Name, maxChecksumsBytes)
	}
	return b, nil
}

// parseChecksums reads the `<sha256>  <name>` lines goreleaser emits.
func parseChecksums(b []byte) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		if !ok {
			return nil, fmt.Errorf("server: malformed checksums line %q", line)
		}
		// The separator is two spaces, and a binary-mode manifest marks the
		// name with a leading '*'.
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if !ota.ValidSHA256(sum) || name == "" {
			return nil, fmt.Errorf("server: malformed checksums line %q", line)
		}
		out[name] = sum
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("server: checksums manifest is empty")
	}
	return out, nil
}
