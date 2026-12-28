// Package events passes what happens on to the pages that are open.
package events

import (
	"context"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// queueSize is how many events may wait for one subscriber.
const queueSize = 64

var _ ports.EventPublisher = (*Hub)(nil)

// Hub hands every event to every subscriber, within this process.
type Hub struct {
	mu          sync.Mutex
	last        uint64
	subscribers map[chan domain.Event]struct{}
}

// New returns a Hub without subscribers. Its IDs start at the time, so that they are higher
// than those from before a restart.
func New() *Hub {
	return &Hub{
		last:        uint64(time.Now().UnixMicro()),
		subscribers: map[chan domain.Event]struct{}{},
	}
}

// Publish gives the event an ID and hands it out. It never waits: a subscriber that has not
// kept up loses what it has not read yet, and gets domain.EventResync in its place.
func (h *Hub) Publish(event domain.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.last++
	event.ID, event.At = h.last, time.Now()

	for queue := range h.subscribers {
		select {
		case queue <- event:
			continue
		default:
		}

		// Nobody else sends, so what is taken out here leaves room for the two below.
		missed := event.ID - 1

		for empty := false; !empty; {
			select {
			case <-queue:
			default:
				empty = true
			}
		}

		queue <- domain.Event{ID: missed, At: event.At, Kind: domain.EventResync}

		queue <- event
	}
}

// Subscribe returns the events from now on. The channel is closed once ctx ends.
func (h *Hub) Subscribe(ctx context.Context) <-chan domain.Event {
	queue := make(chan domain.Event, queueSize)

	h.mu.Lock()
	h.subscribers[queue] = struct{}{}
	h.mu.Unlock()

	context.AfterFunc(ctx, func() {
		h.mu.Lock()
		defer h.mu.Unlock()

		delete(h.subscribers, queue)
		close(queue)
	})

	return queue
}

// Subscribers says how many there are.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return len(h.subscribers)
}
