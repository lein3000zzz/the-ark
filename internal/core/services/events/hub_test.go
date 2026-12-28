package events_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
)

func change() domain.Event {
	return domain.Event{Kind: domain.EventWidgetChanged, Change: &domain.Change{Action: domain.ActionUpdated}}
}

// drain reads what waits already.
func drain(queue <-chan domain.Event) []domain.Event {
	var read []domain.Event

	for {
		select {
		case event, open := <-queue:
			if !open {
				return read
			}

			read = append(read, event)
		default:
			return read
		}
	}
}

func requireRising(t *testing.T, read []domain.Event) {
	t.Helper()

	for i := 1; i < len(read); i++ {
		require.Greater(t, read[i].ID, read[i-1].ID)
	}
}

func TestEveryoneGetsEveryEvent(t *testing.T) {
	t.Parallel()

	hub := events.New()
	hub.Publish(change())

	first, second := hub.Subscribe(t.Context()), hub.Subscribe(t.Context())
	hub.Publish(change())
	hub.Publish(change())

	for _, queue := range []<-chan domain.Event{first, second} {
		read := drain(queue)
		require.Len(t, read, 2, "nothing from before subscribing")
		requireRising(t, read)
	}
}

func TestIDsGoOnAfterARestart(t *testing.T) {
	t.Parallel()

	before := events.New()
	old := before.Subscribe(t.Context())
	before.Publish(change())
	time.Sleep(time.Millisecond)

	after := events.New()
	fresh := after.Subscribe(t.Context())
	after.Publish(change())

	assert.Greater(t, (<-fresh).ID, (<-old).ID)
}

// A page that does not read must hold up neither the publisher nor the other pages, and has to
// hear that it missed something.
func TestSlowSubscriber(t *testing.T) {
	t.Parallel()

	const published = 1000

	hub := events.New()
	slow := hub.Subscribe(t.Context())
	quick := hub.Subscribe(t.Context())

	var last uint64

	for range published {
		hub.Publish(change())

		event := <-quick
		require.Equal(t, domain.EventWidgetChanged, event.Kind)
		last = event.ID
	}

	read := drain(slow)
	require.Less(t, len(read), published)
	assert.Equal(t, domain.EventResync, read[0].Kind, "the first thing it hears is that it missed some")
	assert.Equal(t, last, read[len(read)-1].ID, "the newest is not lost")
	requireRising(t, read)

	hub.Publish(change())
	assert.Equal(t, domain.EventWidgetChanged, (<-slow).Kind, "it goes on as usual")
}

func TestUnsubscribe(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hub := events.New()
		ctx, cancel := context.WithCancel(t.Context())
		queue := hub.Subscribe(ctx)

		stays, stop := context.WithCancel(t.Context())
		defer stop()

		other := hub.Subscribe(stays)

		assert.Equal(t, 2, hub.Subscribers())

		cancel()
		synctest.Wait()

		assert.Equal(t, 1, hub.Subscribers())

		_, open := <-queue
		assert.False(t, open)

		hub.Publish(change())
		assert.Len(t, drain(other), 1)
	})
}

func TestSubscribersComeAndGoWhilePublishing(t *testing.T) {
	t.Parallel()

	hub := events.New()

	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			for range 200 {
				hub.Publish(change())
			}
		})
		group.Go(func() {
			for range 50 {
				ctx, cancel := context.WithCancel(t.Context())
				queue := hub.Subscribe(ctx)

				<-queue
				cancel()

				for range queue {
					continue
				}
			}
		})
	}

	finished := make(chan struct{})

	go func() { group.Wait(); close(finished) }()

	// The last readers may need another event.
	for {
		select {
		case <-finished:
			assert.Eventually(t, func() bool { return hub.Subscribers() == 0 }, time.Second, time.Millisecond)

			return
		default:
			hub.Publish(change())
		}
	}
}
