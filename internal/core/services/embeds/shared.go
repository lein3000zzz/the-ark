package embeds

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// maxRenders is how many embeds are put together at the same time, so that strangers leave
	// some of the database's connections to everyone else.
	maxRenders = 3
	// renderTimeout is for one that several pages wait for, none of which can end it.
	renderTimeout = 10 * time.Second
)

// sharedViews lets all the pages that have the same embed open use one view of it. Otherwise each
// measurement would be read from the database again for every one of them.
type sharedViews struct {
	turns chan struct{}

	mu    *sync.Mutex
	known map[uuid.UUID]*sharedView
}

type sharedView struct {
	// version is when the embed itself was changed last.
	version time.Time
	started time.Time
	done    chan struct{}
	view    View
	err     error
}

func newSharedViews() sharedViews {
	return sharedViews{
		turns: make(chan struct{}, maxRenders), mu: &sync.Mutex{}, known: map[uuid.UUID]*sharedView{},
	}
}

// renderInTurn is render, a few at a time.
func (s *Service) renderInTurn(ctx context.Context, embed domain.Embed) (View, error) {
	select {
	case s.shared.turns <- struct{}{}:
		defer func() { <-s.shared.turns }()

		return s.render(ctx, embed)
	case <-ctx.Done():
		return View{}, fmt.Errorf("wait to show an embed: %w", ctx.Err())
	}
}

// get returns a view that was begun after some time, a new one if there is none. Nobody may
// change what it returns.
func (v *sharedViews) get(
	ctx context.Context, embed domain.Embed, since time.Time,
	render func(context.Context, domain.Embed) (View, error),
) (View, error) {
	v.mu.Lock()

	current := v.known[embed.ID]
	if current == nil || !current.started.After(since) || !current.version.Equal(embed.UpdatedAt) {
		current = &sharedView{version: embed.UpdatedAt, started: time.Now(), done: make(chan struct{})}
		v.known[embed.ID] = current

		go func() {
			// The page that asked first may leave while others wait.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renderTimeout)
			defer cancel()
			defer close(current.done)

			current.view, current.err = render(ctx, embed)
		}()
	}

	v.mu.Unlock()

	select {
	case <-current.done:
		return current.view, current.err
	case <-ctx.Done():
		return View{}, fmt.Errorf("wait for an embed: %w", ctx.Err())
	}
}

// forget is for an embed that nobody can see any more.
func (v *sharedViews) forget(id uuid.UUID) {
	v.mu.Lock()
	defer v.mu.Unlock()

	delete(v.known, id)
}
