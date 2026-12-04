// Package rate is a small in-memory fixed-window limiter for abuse-prone public endpoints.
package rate

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Limiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string]*bucket
}

type bucket struct {
	count int
	reset time.Time
}

func New(n int, window time.Duration) *Limiter {
	return &Limiter{n: n, window: window, hits: map[string]*bucket{}}
}

// Allow reports whether key may proceed.
func (l *Limiter) Allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.hits[key]
	if b == nil || now.After(b.reset) {
		b = &bucket{reset: now.Add(l.window)}
		l.hits[key] = b
		if len(l.hits) > 20000 {
			for k, v := range l.hits {
				if now.After(v.reset) {
					delete(l.hits, k)
				}
			}
		}
	}
	b.count++
	return b.count <= l.n
}

// Fail records a failure for key and reports whether the key is now locked out.
// Use Allow for per-request limits and Locked/Fail for "N failures then lock".
func (l *Limiter) Locked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.hits[key]
	return b != nil && time.Now().Before(b.reset) && b.count >= l.n
}

func (l *Limiter) Fail(key string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.hits[key]
	if b == nil || now.After(b.reset) {
		b = &bucket{reset: now.Add(l.window)}
		l.hits[key] = b
	}
	b.count++
}

// IP returns the client address (socket peer; put a trusted proxy's real-IP middleware in front if needed).
func IP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// Middleware rejects requests over the per-IP limit.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow(IP(r)) {
			httpx.WriteError(w, r, httpx.Err(429, "rate_limited", "too many requests, slow down"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
