package httpapi

import (
	"net/netip"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// A page with a dozen embeds asks for each twice, and several people may share an address.
	strangerRequests = 300
	strangerWindow   = time.Minute

	// strangerStreams is how many embeds one address can keep open, and allStreams how many
	// there can be of all of them.
	strangerStreams = 40
	allStreams      = 1000

	// maxStrangers bounds the memory a flood of addresses can take.
	maxStrangers = 50_000

	// Neighbours in one IPv6 network of this size are usually one customer.
	ipv6Network = 64
)

// strangerLimits counts what those without a session ask for, by address.
type strangerLimits struct {
	now func() time.Time

	mu       sync.Mutex
	requests map[netip.Prefix]strangerCount
	streams  map[netip.Prefix]int
	open     int
}

type strangerCount struct {
	requests int
	ends     time.Time
}

func newStrangerLimits() *strangerLimits {
	return &strangerLimits{
		now: time.Now, requests: map[netip.Prefix]strangerCount{}, streams: map[netip.Prefix]int{},
	}
}

// networkOf is what is counted as one visitor. Those whose address is not known count as one.
func networkOf(addr netip.Addr) netip.Prefix {
	bits := addr.BitLen()
	if addr.Is6() {
		bits = ipv6Network
	}

	network, err := addr.Prefix(bits)
	if err != nil {
		return netip.Prefix{}
	}

	return network
}

// take counts a request, or returns a domain.RateLimitError.
func (l *strangerLimits) take(addr netip.Addr) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	now, network := l.now(), networkOf(addr)

	current, ok := l.requests[network]
	if !ok || !now.Before(current.ends) {
		l.makeRoom(now)

		current = strangerCount{ends: now.Add(strangerWindow)}
	}

	if current.requests >= strangerRequests {
		return &domain.RateLimitError{RetryAfter: current.ends.Sub(now)}
	}

	current.requests++
	l.requests[network] = current

	return nil
}

func (l *strangerLimits) makeRoom(now time.Time) {
	if len(l.requests) < maxStrangers {
		return
	}

	for network, count := range l.requests {
		if !now.Before(count.ends) {
			delete(l.requests, network)
		}
	}

	// All of them still count: any one has to go.
	for network := range l.requests {
		if len(l.requests) < maxStrangers {
			break
		}

		delete(l.requests, network)
	}
}

// openStream counts a stream until leave is called, which may be more than once.
func (l *strangerLimits) openStream(addr netip.Addr) (leave func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	network := networkOf(addr)

	if l.streams[network] >= strangerStreams || l.open >= allStreams {
		return nil, &domain.RateLimitError{RetryAfter: strangerWindow}
	}

	l.streams[network]++
	l.open++

	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()

		l.open--

		if l.streams[network]--; l.streams[network] <= 0 {
			delete(l.streams, network)
		}
	}), nil
}
