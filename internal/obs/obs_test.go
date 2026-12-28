package obs

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/config"
)

func TestTracesURL(t *testing.T) {
	t.Parallel()

	for endpoint, want := range map[string]string{
		"http://collector:4318":             "http://collector:4318/v1/traces",
		"https://collector.example.com/":    "https://collector.example.com/v1/traces",
		"http://collector:4318/custom/otlp": "http://collector:4318/custom/otlp",
	} {
		got, err := tracesURL(endpoint)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestBoundedStopsWaiting(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	stuck := func(context.Context) error {
		<-release

		return nil
	}

	require.ErrorIs(t, bounded(stuck, 10*time.Millisecond)(t.Context()), context.DeadlineExceeded)
	require.NoError(t, bounded(func(context.Context) error { return nil }, time.Minute)(t.Context()))
}

// Not parallel: it installs process-wide tracing.
func TestSetupServesAdmin(t *testing.T) {
	addr := freeAddr(t)

	stack, err := Setup(t.Context(), config.Config{AdminAddr: addr})
	require.NoError(t, err)

	for path, want := range map[string]string{"/metrics": "go_goroutines", "/debug/pprof/": "heap"} {
		assert.Contains(t, fetch(t, "http://"+addr+path), want)
	}

	// The port is taken now, which has to stop a second start.
	_, err = Setup(t.Context(), config.Config{AdminAddr: addr})
	require.ErrorContains(t, err, addr)

	require.NoError(t, stack.Shutdown(context.Background()))
	assert.Empty(t, stack.AdminErrors)
}

func freeAddr(t *testing.T) string {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	return listener.Addr().String()
}

func fetch(t *testing.T, url string) string {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	require.NoError(t, err)

	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)

	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return string(body)
}
