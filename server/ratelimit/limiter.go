// Package ratelimit provides a small in-process token bucket registry.
package ratelimit

import (
	"sync"
	"time"
)

type bucket struct {
	tokens  float64
	last    time.Time
	rate    float64
	burst   float64
	visited time.Time
}

// Limiter is safe for concurrent use and lazily evicts idle buckets.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	rate    float64
	burst   float64
	idleTTL time.Duration
}

// New creates a limiter with the given refill rate (tokens/second) and burst.
func New(rate, burst float64, idleTTL time.Duration) *Limiter {
	return &Limiter{
		buckets: make(map[string]*bucket),
		rate:    rate,
		burst:   burst,
		idleTTL: idleTTL,
	}
}

// Allow consumes one token for key.
func (l *Limiter) Allow(key string) bool {
	return l.AllowN(key, 1)
}

// AllowN consumes n tokens for key.
func (l *Limiter) AllowN(key string, n float64) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, rate: l.rate, burst: l.burst}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * b.rate
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
	b.visited = now
	if b.tokens < n {
		return false
	}
	b.tokens -= n
	return true
}

// Cleanup removes buckets that have not been used for idleTTL.
// Call it periodically from a goroutine.
func (l *Limiter) Cleanup() {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.idleTTL <= 0 {
		return
	}
	for key, b := range l.buckets {
		if now.Sub(b.visited) > l.idleTTL {
			delete(l.buckets, key)
		}
	}
}
