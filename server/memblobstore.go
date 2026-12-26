package server

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/ArmornetIO/ota"
)

// MemBlobStore keeps artifacts in memory instead of on disk.
//
// Nothing here wants durability: a blob is named by its own hash and can always
// be fetched again, so the only thing a disk buys is a warm start. What it costs
// is a volume to size, an eviction threshold to breach, and a restart that
// re-reads bytes it could have re-fetched. Memory is the honest shape for a
// re-fetchable cache — but it is charged against the process's memory limit, so
// the cap is not optional: an unbounded map takes the whole server down rather
// than just the cache.
//
// Artifacts are held gzipped, and Put compresses as it reads: an agent binary
// shrinks to roughly a third, and the bytes in flight during ingest never
// exceed what is admitted. Reading the artifact whole first (io.ReadAll) costs up
// to twice its raw size per download.
type MemBlobStore struct {
	cap int64

	mu   sync.Mutex
	used int64
	// order is most-recently-used first; each element's value is the sha256.
	order   *list.List
	entries map[string]*memBlob
}

type memBlob struct {
	gz   []byte // the artifact, gzipped
	size int64  // its uncompressed length, so Seek(0, End) needs no inflate
	at   time.Time
	elem *list.Element
}

// NewMemBlobStore bounds the cache at capBytes of compressed artifacts.
func NewMemBlobStore(capBytes int64) (*MemBlobStore, error) {
	if capBytes <= 0 {
		return nil, fmt.Errorf("server: blob cache cap must be positive, got %d", capBytes)
	}
	return &MemBlobStore{cap: capBytes, order: list.New(), entries: map[string]*memBlob{}}, nil
}

// Open implements BlobStore.
//
// The returned reader holds the byte slice itself, not a reference into the
// cache, so an eviction mid-download cannot truncate a response in flight.
func (m *MemBlobStore) Open(_ context.Context, sum string) (io.ReadSeekCloser, time.Time, error) {
	if !ota.ValidSHA256(sum) {
		return nil, time.Time{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.entries[sum]
	if !ok {
		return nil, time.Time{}, ErrNotFound
	}
	m.order.MoveToFront(b.elem)
	return &gzSeeker{gz: b.gz, size: b.size}, b.at, nil
}

// errOverCap stops a Put as soon as its compressed bytes outgrow the cache.
var errOverCap = errors.New("server: artifact exceeds the cache cap")

// Put implements BlobStore. Like FSBlobStore it refuses bytes that do
// not hash to sum, and admits nothing until the hash has been checked — a
// half-read or wrong artifact must never become reachable under a good name.
func (m *MemBlobStore) Put(_ context.Context, sum string, r io.Reader) error {
	if !ota.ValidSHA256(sum) {
		return fmt.Errorf("server: invalid sha256 %q", sum)
	}
	gz, size, got, err := gzipAndHash(r, m.cap)
	if errors.Is(err, errOverCap) {
		// Admitting it would evict everything else and still not fit.
		return fmt.Errorf("server: artifact does not fit the %d-byte cache cap", m.cap)
	}
	if err != nil {
		return err
	}
	if got != sum {
		return fmt.Errorf("server: content hashes to %s, not %s", got, sum)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.entries[sum]; ok {
		return nil
	}
	n := int64(len(gz))
	for m.used+n > m.cap {
		oldest := m.order.Back()
		if oldest == nil {
			break
		}
		m.evict(oldest.Value.(string))
	}
	m.entries[sum] = &memBlob{gz: gz, size: size, at: time.Now(), elem: m.order.PushFront(sum)}
	m.used += n
	return nil
}

// gzipAndHash compresses r into memory while hashing what it reads, refusing
// once the compressed output passes limit.
//
// BestSpeed: ingest shares a CPU with serving, and on Go binaries the higher
// levels buy a few percent of size for several times the time.
func gzipAndHash(r io.Reader, limit int64) (gz []byte, size int64, sum string, err error) {
	out := &cappedBuffer{limit: limit}
	zw, _ := gzip.NewWriterLevel(out, gzip.BestSpeed) // a constant level never errs
	h := sha256.New()
	size, err = io.Copy(zw, io.TeeReader(r, h))
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		return nil, 0, "", err
	}
	return out.Bytes(), size, hex.EncodeToString(h.Sum(nil)), nil
}

type cappedBuffer struct {
	bytes.Buffer
	limit int64
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if int64(c.Len()+len(p)) > c.limit {
		return 0, errOverCap
	}
	return c.Buffer.Write(p)
}

// Used reports the compressed bytes currently held, for telemetry and tests.
func (m *MemBlobStore) Used() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.used
}

// Len reports how many artifacts are held.
func (m *MemBlobStore) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// evict drops one entry. The caller holds the lock.
func (m *MemBlobStore) evict(sum string) {
	b, ok := m.entries[sum]
	if !ok {
		return
	}
	m.order.Remove(b.elem)
	delete(m.entries, sum)
	m.used -= int64(len(b.gz))
}

// gzSeeker serves a gzipped artifact as its raw bytes. Inflating starts on the
// first Read, so http.ServeContent's size probe (Seek to the end and back)
// costs nothing. A Range resume seeks forward by inflating and discarding up to
// the offset: resumes are rare, and storing raw bytes to make them cheap would
// triple the cache.
type gzSeeker struct {
	gz   []byte
	size int64
	pos  int64 // where the caller is

	zr   *gzip.Reader
	zpos int64 // where zr is
}

func (s *gzSeeker) Read(p []byte) (int, error) {
	if s.pos >= s.size {
		return 0, io.EOF
	}
	if s.zr == nil || s.zpos > s.pos {
		zr, err := gzip.NewReader(bytes.NewReader(s.gz))
		if err != nil {
			return 0, err
		}
		s.zr, s.zpos = zr, 0
	}
	if s.zpos < s.pos {
		n, err := io.CopyN(io.Discard, s.zr, s.pos-s.zpos)
		s.zpos += n
		if err != nil {
			return 0, err
		}
	}
	n, err := s.zr.Read(p)
	s.zpos += int64(n)
	s.pos = s.zpos
	return n, err
}

func (s *gzSeeker) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += s.pos
	case io.SeekEnd:
		offset += s.size
	default:
		return 0, fmt.Errorf("server: invalid whence %d", whence)
	}
	if offset < 0 {
		return 0, fmt.Errorf("server: negative seek position %d", offset)
	}
	s.pos = offset
	return offset, nil
}

func (s *gzSeeker) Close() error { return nil }
