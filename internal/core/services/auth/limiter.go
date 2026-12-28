package auth

import (
	"net/netip"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	limitWindow = 15 * time.Minute

	// maxLimiterKeys bounds the memory a flood of addresses can take.
	maxLimiterKeys = 50_000

	// Neighbours in one IPv6 network of this size are usually one customer.
	ipv6Bits = 64
)

// limiter counts tries by key. A key's window starts with its first try.
type limiter struct {
	limit int
	now   func() time.Time

	mu      sync.Mutex
	windows map[string]window
}

type window struct {
	tries int
	ends  time.Time
}

func newLimiter(limit int, now func() time.Time) *limiter {
	return &limiter{limit: limit, now: now, windows: make(map[string]window)}
}

// take uses up one try, or returns a domain.RateLimitError.
func (l *limiter) take(key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()

	current, ok := l.windows[key]
	if !ok || !now.Before(current.ends) {
		l.makeRoom(now)

		current = window{ends: now.Add(limitWindow)}
	}

	if current.tries >= l.limit {
		return &domain.RateLimitError{RetryAfter: current.ends.Sub(now)}
	}

	current.tries++
	l.windows[key] = current

	return nil
}

// forget gives a key all of its tries back.
func (l *limiter) forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	delete(l.windows, key)
}

func (l *limiter) makeRoom(now time.Time) {
	if len(l.windows) < maxLimiterKeys {
		return
	}

	for key, w := range l.windows {
		if !now.Before(w.ends) {
			delete(l.windows, key)
		}
	}

	// All of them still count: any one has to go.
	for key := range l.windows {
		if len(l.windows) < maxLimiterKeys {
			break
		}

		delete(l.windows, key)
	}
}

// addressKey is the client's address, or its network for IPv6.
func addressKey(client domain.Client) string {
	addr, err := netip.ParseAddr(client.IP)
	if err != nil {
		return "unknown"
	}

	if addr.Is6() {
		if prefix, err := addr.Prefix(ipv6Bits); err == nil {
			return prefix.String()
		}
	}

	return addr.String()
}

// accountKey counts tries at one account, from anywhere. The tailnet has a count of its own,
// so that strangers on the internet cannot keep the owner out at home.
func accountKey(client domain.Client, email string) string {
	if client.OnTailnet() {
		return "tailnet:" + email
	}

	return "public:" + email
}
