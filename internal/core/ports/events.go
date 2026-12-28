package ports

import "github.com/lein3000zzz/the-ark/internal/core/domain"

// EventPublisher tells the pages that are open what happened. It never waits for them.
type EventPublisher interface {
	Publish(event domain.Event)
}
