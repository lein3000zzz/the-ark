package updaterclient_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/updaterclient"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/updater"
	"github.com/lein3000zzz/the-ark/internal/updatertest"
)

const token = "0123456789abcdef0123456789abcdef"

// This asks the updater itself.
func TestClient(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	server, err := updater.NewServer(updater.ServerOptions{
		Token: token, Launcher: stack.Docker(), State: updater.NewState(stack.StateDir), Log: logging.Noop(),
	})
	require.NoError(t, err)

	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)

	client := updaterclient.New(listening.URL, token)
	assert.True(t, client.Configured())

	job, err := client.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.UpdateJob{State: domain.UpdateIdle}, job)

	release := stack.Hold()

	job, err = client.Apply(t.Context(), "1.1.0")
	require.NoError(t, err)
	assert.Equal(t, domain.UpdateRunning, job.State)
	assert.Equal(t, "1.1.0", job.TargetVersion)

	_, err = client.Apply(t.Context(), "1.1.0")
	require.ErrorIs(t, err, domain.ErrUpdating)

	release()
	stack.Wait()

	done, err := client.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.UpdateSucceeded, done.State)
	assert.Equal(t, "1.0.0", done.PreviousVersion)
	assert.True(t, job.StartedAt.Equal(done.StartedAt), "it is the same update")
	assert.NotEmpty(t, done.LogTail)

	_, err = client.Apply(t.Context(), "latest")
	require.ErrorIs(t, err, domain.ErrUpdaterFailed)
	require.ErrorContains(t, err, "not a version")

	_, err = updaterclient.New(listening.URL, "x"+token).Status(t.Context())
	require.ErrorIs(t, err, domain.ErrUpdaterFailed)
	require.ErrorContains(t, err, "ARK_UPDATER_TOKEN is not the same")
	assert.NotContains(t, err.Error(), token)
}

func TestNoUpdater(t *testing.T) {
	t.Parallel()

	client := updaterclient.New("http://updater:8080", "")
	assert.False(t, client.Configured())

	_, err := client.Status(t.Context())
	require.ErrorIs(t, err, domain.ErrNoUpdater)

	_, err = client.Apply(t.Context(), "1.1.0")
	require.ErrorIs(t, err, domain.ErrNoUpdater)
}

func TestSomethingElseAnswers(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		handler http.HandlerFunc
		reason  string
	}{
		"another API": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"state":"fine"}`)) }, "makes no sense"},
		"a web page":  {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, "does not answer at"},
		"nothing":     {http.NotFound, "404"},
	} {
		server := httptest.NewServer(test.handler)
		_, err := updaterclient.New(server.URL, token).Status(t.Context())

		server.Close()
		require.ErrorIs(t, err, domain.ErrUpdaterFailed, name)

		if name != "nothing" {
			require.ErrorContains(t, err, test.reason, name)
		}
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	_, err := updaterclient.New(gone.URL, token).Status(t.Context())
	require.ErrorContains(t, err, "does not answer at "+gone.URL)
}
