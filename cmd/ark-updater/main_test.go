package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func environment(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestCommands(t *testing.T) {
	t.Parallel()

	for _, command := range []string{"version", "help"} {
		var stdout, stderr bytes.Buffer

		require.NoError(t, run(t.Context(), []string{command}, environment(nil), &stdout, &stderr))
		assert.NotEmpty(t, stdout.String())
		assert.Empty(t, stderr.String())
	}

	for _, args := range [][]string{{"nope"}, {"serve", "extra"}} {
		var stdout, stderr bytes.Buffer

		require.ErrorIs(t, run(t.Context(), args, environment(nil), &stdout, &stderr), errUsage)
		assert.NotEmpty(t, stderr.String())
	}
}

func TestServeNeedsAToken(t *testing.T) {
	t.Parallel()

	for _, token := range []string{"", "short"} {
		err := run(t.Context(), nil, environment(map[string]string{"ARK_UPDATER_TOKEN": token}), &bytes.Buffer{}, &bytes.Buffer{})
		require.ErrorContains(t, err, "ARK_UPDATER_TOKEN: must be at least 32 characters")
	}
}

func TestServeEndsWithItsContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.NoError(t, run(ctx, []string{"serve"}, environment(map[string]string{
		"ARK_UPDATER_TOKEN": "0123456789abcdef0123456789abcdef", "ARK_UPDATER_ADDR": "127.0.0.1:0",
		"ARK_UPDATER_STATE_DIR": t.TempDir(),
	}), &bytes.Buffer{}, &bytes.Buffer{}))
}
