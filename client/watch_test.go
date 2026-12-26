package client

import (
	"context"
	"testing"
	"time"
)

func (m *memTransport) checked() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checks
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWatchChecksOnNoticeAndStops(t *testing.T) {
	e := newEnv(t)
	c := e.client("1.0.0", nil)
	ctx, cancel := context.WithCancel(context.Background())
	now := make(chan struct{})
	done := make(chan struct{})
	go func() { c.Watch(ctx, time.Hour, now); close(done) }()

	now <- struct{}{}
	waitFor(t, func() bool { return e.tr.checked() == 1 })
	now <- struct{}{}
	waitFor(t, func() bool { return e.tr.checked() == 2 })

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not stop with its context")
	}
}

func TestWatchChecksOnInterval(t *testing.T) {
	e := newEnv(t)
	c := e.client("1.0.0", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Watch(ctx, 30*time.Millisecond, nil)
	waitFor(t, func() bool { return e.tr.checked() >= 3 })
}
