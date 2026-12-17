package ratelimit

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTest(rate float64, burst int) (*Limiter, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	l := New(rate, burst)
	l.now = c.now
	return l, c
}

func TestBurstThenRefill(t *testing.T) {
	l, clock := newTest(2, 3) // 2 tokens/s, burst of 3

	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d of burst rejected", i+1)
		}
	}
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("4th request should be rejected")
	}
	if retry != 500*time.Millisecond {
		t.Fatalf("retryAfter = %v, want 500ms", retry)
	}

	clock.advance(500 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("should allow after refill")
	}
}

func TestClientsAreIndependent(t *testing.T) {
	l, _ := newTest(1, 1)
	l.Allow("a")
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("a should be limited")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("b should not be affected by a")
	}
}

func TestRefillNeverExceedsBurst(t *testing.T) {
	l, clock := newTest(10, 2)
	clock.advance(time.Hour)
	allowed := 0
	for range 5 {
		if ok, _ := l.Allow("a"); ok {
			allowed++
		}
	}
	if allowed != 2 {
		t.Fatalf("allowed %d after long idle, want burst of 2", allowed)
	}
}

func TestCleanup(t *testing.T) {
	l, clock := newTest(1, 1)
	l.Allow("old")
	clock.advance(10 * time.Minute)
	l.Allow("new")
	if n := l.Cleanup(5 * time.Minute); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
}
