package httpapi

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

// Whoever is signed out elsewhere must not go on listening here.
func TestStreamEndsWithTheSession(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		service, err := auth.New(auth.Options{
			Store: memstore.New(), Mailer: &memstore.Mailbox{}, Log: logging.Noop(), CodeKey: []byte("a key for tests"),
			HashCost: auth.HashCost{MemoryKiB: 8, Passes: 1, Threads: 1},
		})
		require.NoError(t, err)

		signIn, err := service.Setup(t.Context(), domain.Client{}, auth.NewAccount{
			Email: "ada@example.com", DisplayName: "Ada", Password: "correct horse battery",
		})
		require.NoError(t, err)

		h := &handlers{Options: Options{Auth: service}, log: logging.Noop()}
		events, stream := make(chan domain.Event), make(chan Event)

		go h.forward(t.Context(), visitor{session: signIn.Session.Value}, events, stream)

		time.Sleep(10 * sessionCheckInterval)

		events <- domain.Event{ID: 7, Kind: domain.EventResync}

		assert.Equal(t, Event{ID: "7", Name: "resync", Data: []byte("{}")}, <-stream)

		who, err := service.Authenticate(t.Context(), domain.Client{}, signIn.Session.Value)
		require.NoError(t, err)
		require.NoError(t, service.Logout(t.Context(), domain.Client{}, who))

		_, open := <-stream
		assert.False(t, open)
	})
}
