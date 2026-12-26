package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ArmornetIO/ota/verify"
)

type stubVerifier struct{ err error }

func (s stubVerifier) Verify(context.Context, []byte, []byte) (verify.Identity, error) {
	return verify.Identity{}, s.err
}
func (stubVerifier) Kind() string { return "sigstore" }

type stubSource struct {
	rels []SourceRelease
	err  error
}

func (s stubSource) Name() string { return "stub" }
func (s stubSource) Releases(context.Context) ([]SourceRelease, error) {
	return s.rels, s.err
}

// The mirror tests run against the real MemBlobStore rather than a fake: its
// hash-check-before-admit contract is the thing under test, and Open
// fetches concurrently, so the store's locking is part of the behaviour.
// testRelease builds a release whose checksums.txt matches its archives,
// optionally corrupting one archive's bytes.
func testRelease(corrupt string) SourceRelease {
	archives := map[string][]byte{
		"app_darwin_arm64.tar.gz": []byte("darwin-arm64-bytes"),
		"app_linux_amd64.tar.gz":  []byte("linux-amd64-bytes"),
	}
	var lines []string
	var assets []Asset
	for name, body := range archives {
		lines = append(lines, sha256hexOf(body)+"  "+name)
		if name == corrupt {
			body = []byte("tampered")
		}
		assets = append(assets, asset(name, body))
	}
	sums := []byte(strings.Join(lines, "\n") + "\n")
	assets = append(assets,
		asset(checksumsAsset, sums),
		asset(checksumsAsset+".sigstore.json", []byte("bundle")),
	)
	return SourceRelease{Tag: "v0.0.101", Assets: assets}
}

func newTestMirror(t *testing.T, rel SourceRelease, verr error) (*Mirror, *MemBlobStore) {
	t.Helper()
	blobs, err := NewMemBlobStore(1 << 20)
	if err != nil {
		t.Fatalf("NewMemBlobStore: %v", err)
	}
	return &Mirror{
		tag:      "v0.0.101",
		src:      stubSource{rels: []SourceRelease{rel}},
		blobs:    blobs,
		verifier: stubVerifier{err: verr},
		log:      slog.New(slog.DiscardHandler),
		digests:  map[string]string{},
		assets:   map[string]Asset{},
		fetching: map[string]chan struct{}{},
	}, blobs
}

func TestSyncReadsOnlyThePinnedRelease(t *testing.T) {
	d, _ := newTestMirror(t, testRelease(""), nil)
	d.tag = "v0.0.100"
	if _, err := d.Sync(context.Background()); err == nil {
		t.Fatal("a mirror pinned to a version indexed another release")
	}
}

func TestLatestTakesTheNewestRelease(t *testing.T) {
	newest := testRelease("")
	newest.Tag = "v0.0.101"
	older := SourceRelease{Tag: "v0.0.100"}
	d, _ := newTestMirror(t, newest, nil)
	d.tag = LatestTag
	d.src = stubSource{rels: []SourceRelease{newest, older}}

	res, err := d.Sync(context.Background())
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if res.Indexed != 2 {
		t.Fatalf("got %+v, want the newest release's 2 archives", res)
	}
}

func TestSyncIndexesWithoutDownloading(t *testing.T) {
	d, blobs := newTestMirror(t, testRelease(""), nil)

	res, err := d.Sync(context.Background())
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if res.Indexed != 2 {
		t.Fatalf("got %+v, want 2 indexed", res)
	}
	if _, ok := d.Digest("app_darwin_arm64.tar.gz"); !ok {
		t.Fatal("darwin/arm64 did not resolve — the platform this whole path exists for")
	}
	// The point of syncing lazily: a bounded cache must not be filled with
	// every platform on a timer, or it evicts and re-downloads forever.
	if blobs.Len() != 0 {
		t.Fatalf("Sync downloaded %d blobs, want 0", blobs.Len())
	}
}

func TestOpenFetchesOnMiss(t *testing.T) {
	d, blobs := newTestMirror(t, testRelease(""), nil)
	ctx := context.Background()
	if _, err := d.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	rc, _, err := d.Open(ctx, "app_darwin_arm64.tar.gz")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "darwin-arm64-bytes" {
		t.Fatalf("read %q, want the artifact's bytes", got)
	}
	// Only the requested platform is pulled.
	if blobs.Len() != 1 {
		t.Fatalf("stored %d blobs, want 1", blobs.Len())
	}
}

func TestConcurrentOpensFetchOnce(t *testing.T) {
	rel := testRelease("")
	var pulls atomic.Int32
	for i, a := range rel.Assets {
		if !strings.HasPrefix(a.Name, "app_") {
			continue
		}
		open := a.Open
		rel.Assets[i].Open = func(ctx context.Context) (io.ReadCloser, error) {
			pulls.Add(1)
			return open(ctx)
		}
	}
	d, _ := newTestMirror(t, rel, nil)
	ctx := context.Background()
	if _, err := d.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rc, _, err := d.Open(ctx, "app_darwin_arm64.tar.gz")
			if err != nil {
				return
			}
			rc.Close()
		}()
	}
	wg.Wait()

	// Eight simultaneous installs of one platform must not be eight downloads.
	if n := pulls.Load(); n != 1 {
		t.Fatalf("pulled the artifact %d times, want 1", n)
	}
}

func TestSyncRefusesUnsignedManifest(t *testing.T) {
	d, blobs := newTestMirror(t, testRelease(""), errors.New("bad signature"))

	if _, err := d.Sync(context.Background()); err == nil {
		t.Fatal("Sync accepted a manifest whose signature did not verify")
	}
	if blobs.Len() != 0 {
		t.Fatalf("stored %d blobs from an unverified manifest, want 0", blobs.Len())
	}
	if _, ok := d.Digest("app_darwin_arm64.tar.gz"); ok {
		t.Fatal("an unverified artifact is resolvable")
	}
}

func TestOpenRefusesTamperedArtifact(t *testing.T) {
	const tampered = "app_darwin_arm64.tar.gz"
	d, blobs := newTestMirror(t, testRelease(tampered), nil)
	ctx := context.Background()
	if _, err := d.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	// The whole point: a name must never serve bytes that did not hash to the
	// signed manifest.
	if _, _, err := d.Open(ctx, tampered); err == nil {
		t.Fatal("Open served an artifact that did not match the signed manifest")
	}
	if blobs.Len() != 0 {
		t.Fatalf("stored %d blobs from a tampered artifact, want 0", blobs.Len())
	}
	// One bad artifact must not take down a good one beside it.
	rc, _, err := d.Open(ctx, "app_linux_amd64.tar.gz")
	if err != nil {
		t.Fatalf("the good artifact beside a tampered one failed: %v", err)
	}
	rc.Close()
}

func TestSyncRebuildsIndexWhenLatestMoves(t *testing.T) {
	d, _ := newTestMirror(t, testRelease(""), nil)
	d.tag = LatestTag
	if _, err := d.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	old, _ := d.Digest("app_darwin_arm64.tar.gz")

	// A newer release shipped, so the same name now means different bytes.
	moved := SourceRelease{Tag: "v0.0.102"}
	body := []byte("a newer darwin build")
	sums := []byte(sha256hexOf(body) + "  app_darwin_arm64.tar.gz\n")
	moved.Assets = []Asset{
		asset("app_darwin_arm64.tar.gz", body),
		asset(checksumsAsset, sums),
		asset(checksumsAsset+".sigstore.json", []byte("bundle")),
	}
	d.src = stubSource{rels: []SourceRelease{moved}}

	if _, err := d.Sync(context.Background()); err != nil {
		t.Fatalf("Sync after move: %v", err)
	}
	got, ok := d.Digest("app_darwin_arm64.tar.gz")
	if !ok || got == old {
		t.Fatal("latest kept resolving to the old release's digest")
	}
	// Artifacts dropped from the release stop resolving, so a name cannot
	// outlive the manifest that vouched for it.
	if _, ok := d.Digest("app_linux_amd64.tar.gz"); ok {
		t.Fatal("an artifact absent from the new release still resolves")
	}
}

func TestSyncRequiresSignatureBesideManifest(t *testing.T) {
	rel := testRelease("")
	var kept []Asset
	for _, a := range rel.Assets {
		if a.Name != checksumsAsset+".sigstore.json" {
			kept = append(kept, a)
		}
	}
	rel.Assets = kept
	d, _ := newTestMirror(t, rel, nil)

	if _, err := d.Sync(context.Background()); err == nil {
		t.Fatal("Sync accepted a manifest with no signature beside it")
	}
}

func TestParseChecksumsRejectsMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"no digest", "  app_linux_amd64.tar.gz\n"},
		{"short digest", "abc  app_linux_amd64.tar.gz\n"},
		{"no name", sha256hexOf([]byte("x")) + "  \n"},
		{"empty", "\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseChecksums([]byte(tc.in)); err == nil {
				t.Fatalf("parseChecksums(%q) accepted malformed input", tc.in)
			}
		})
	}
}

func TestParseChecksumsReadsBinaryMarker(t *testing.T) {
	sum := sha256hexOf([]byte("x"))
	got, err := parseChecksums([]byte(sum + " *app_linux_amd64.tar.gz\n"))
	if err != nil {
		t.Fatalf("parseChecksums: %v", err)
	}
	if got["app_linux_amd64.tar.gz"] != sum {
		t.Fatalf("got %v, want the binary-marked name to parse", got)
	}
}
