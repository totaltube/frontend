package middlewares

import (
	"sync"
	"time"
)

type ipCounter struct {
	count   int
	resetAt time.Time
}

// RateLimiter tracks per-IP request counts within a fixed time window.
// If an IP exceeds threshold within the window, IsFrequent returns true.
type RateLimiter struct {
	mu        sync.Mutex
	counters  map[string]*ipCounter
	threshold int
	window    time.Duration
}

func NewRateLimiter(threshold int, window time.Duration) *RateLimiter {
	rl := &RateLimiter{
		counters:  make(map[string]*ipCounter),
		threshold: threshold,
		window:    window,
	}
	go rl.cleanup()
	return rl
}

// IsFrequent increments the counter for ip and returns true if it exceeds the threshold.
func (rl *RateLimiter) IsFrequent(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	c, ok := rl.counters[ip]
	if !ok || now.After(c.resetAt) {
		c = &ipCounter{count: 0, resetAt: now.Add(rl.window)}
		rl.counters[ip] = c
	}
	c.count++
	return c.count > rl.threshold
}

func (rl *RateLimiter) cleanup() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		rl.mu.Lock()
		now := time.Now()
		for ip, c := range rl.counters {
			if now.After(c.resetAt) {
				delete(rl.counters, ip)
			}
		}
		rl.mu.Unlock()
	}
}
