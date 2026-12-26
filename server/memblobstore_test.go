package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestMemBlobsRefusesMismatchedBytes(t *testing.T) {
	m, err := NewMemBlobStore(1 << 20)
	if err != nil {
		t.Fatalf("NewMemBlobStore: %v", err)
	}
	good := sha256hexOf([]byte("real"))

	if err := m.Put(context.Background(), good, strings.NewReader("tampered")); err == nil {
		t.Fatal("Put stored bytes that did not hash to their key")
	}
	if _, _, err := m.Open(context.Background(), good); !errors.Is(err, ErrNotFound) {
		t.Fatal("a refused artifact is readable")
	}
	if m.Used() != 0 {
		t.Fatalf("used %d bytes after a refused Put, want 0", m.Used())
	}
}

// gzLen is what one payload costs the cache, so caps are stated in payloads
// rather than in gzip's framing overhead.
func gzLen(t *testing.T, body string) int64 {
	t.Helper()
	gz, _, _, err := gzipAndHash(strings.NewReader(body), 1<<20)
	if err != nil {
		t.Fatalf("gzipAndHash: %v", err)
	}
	return int64(len(gz))
}

func TestMemBlobsEvictsLeastRecentlyUsed(t *testing.T) {
	// Cap fits two of the three payloads below; equal-length runs of one byte
	// compress to the same size.
	one := gzLen(t, "aaaaaaaaaa")
	m, err := NewMemBlobStore(2 * one)
	if err != nil {
		t.Fatalf("NewMemBlobStore: %v", err)
	}
	ctx := context.Background()
	put := func(body string) string {
		t.Helper()
		sum := sha256hexOf([]byte(body))
		if err := m.Put(ctx, sum, strings.NewReader(body)); err != nil {
			t.Fatalf("Put(%q): %v", body, err)
		}
		return sum
	}
	a := put("aaaaaaaaaa") // 10 bytes
	b := put("bbbbbbbbbb") // 10 bytes

	// Touch a so b becomes the least recently used.
	if _, _, err := m.Open(ctx, a); err != nil {
		t.Fatalf("Open(a): %v", err)
	}
	c := put("cccccccccc")

	if _, _, err := m.Open(ctx, b); !errors.Is(err, ErrNotFound) {
		t.Fatal("evicted the recently used blob instead of the oldest")
	}
	for _, sum := range []string{a, c} {
		if _, _, err := m.Open(ctx, sum); err != nil {
			t.Fatalf("Open: %v", err)
		}
	}
	if m.Used() != 2*one {
		t.Fatalf("used %d bytes, want %d", m.Used(), 2*one)
	}
}

func TestMemBlobsReaderSurvivesEviction(t *testing.T) {
	m, _ := NewMemBlobStore(2 * gzLen(t, "aaaaaaaaaa"))
	ctx := context.Background()
	body := "aaaaaaaaaa"
	sum := sha256hexOf([]byte(body))
	if err := m.Put(ctx, sum, strings.NewReader(body)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rc, _, err := m.Open(ctx, sum)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()

	// Evict it out from under the open reader, as a download in flight would see.
	for _, s := range []string{"bbbbbbbbbb", "cccccccccc"} {
		if err := m.Put(ctx, sha256hexOf([]byte(s)), strings.NewReader(s)); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != body {
		t.Fatalf("read %q after eviction, want %q — a response was truncated mid-flight", got, body)
	}
}

func TestMemBlobsRefusesOversizedArtifact(t *testing.T) {
	m, _ := NewMemBlobStore(4)
	body := "far too large"
	err := m.Put(context.Background(), sha256hexOf([]byte(body)), strings.NewReader(body))
	if err == nil {
		t.Fatal("Put accepted an artifact larger than the whole cache")
	}
	if m.Used() != 0 {
		t.Fatalf("used %d bytes, want 0 — an oversized Put evicted the cache for nothing", m.Used())
	}
}

// http.ServeContent probes the size by seeking to the end and back, and a Range
// resume seeks into the middle: both must see the raw bytes.
func TestMemBlobsSeeksRawBytes(t *testing.T) {
	m, _ := NewMemBlobStore(1 << 20)
	ctx := context.Background()
	body := strings.Repeat("0123456789", 1000)
	sum := sha256hexOf([]byte(body))
	if err := m.Put(ctx, sum, strings.NewReader(body)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if m.Used() >= int64(len(body)) {
		t.Fatalf("held %d bytes for a %d-byte compressible artifact", m.Used(), len(body))
	}
	rc, _, err := m.Open(ctx, sum)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if end, err := rc.Seek(0, io.SeekEnd); err != nil || end != int64(len(body)) {
		t.Fatalf("Seek(0, End) = %d, %v; want %d", end, err, len(body))
	}
	for _, off := range []int64{0, 4321, 17, int64(len(body))} {
		if _, err := rc.Seek(off, io.SeekStart); err != nil {
			t.Fatalf("Seek(%d): %v", off, err)
		}
		got, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("ReadAll from %d: %v", off, err)
		}
		if string(got) != body[off:] {
			t.Fatalf("read %d bytes from %d, want %d", len(got), off, len(body)-int(off))
		}
	}
}

func sha256hexOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
