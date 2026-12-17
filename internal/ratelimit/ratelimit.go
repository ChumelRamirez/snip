// Package ratelimit implements a per-client token bucket limiter.
//
// Each client gets a bucket holding up to Burst tokens that refills at Rate
// tokens per second. A request spends one token; with an empty bucket it is
// rejected. This allows short bursts while capping the sustained rate.
package ratelimit

import (
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

type Limiter struct {
	rate  float64 // tokens per second
	burst float64
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
}

func New(ratePerSecond float64, burst int) *Limiter {
	return &Limiter{rate: ratePerSecond, burst: float64(burst), now: time.Now, buckets: map[string]*bucket{}}
}

// Allow spends one token for key. When it returns false, retryAfter says
// how long until a token is available.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, found := l.buckets[key]
	if !found {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	// Refill lazily based on elapsed time instead of running a timer per client.
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := (1 - b.tokens) / l.rate
	return false, time.Duration(wait * float64(time.Second))
}

// Cleanup forgets clients whose bucket has been full for longer than idle,
// so memory doesn't grow with every IP ever seen. Call it periodically.
func (l *Limiter) Cleanup(idle time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	removed := 0
	for k, b := range l.buckets {
		if now.Sub(b.last) > idle {
			delete(l.buckets, k)
			removed++
		}
	}
	return removed
}
