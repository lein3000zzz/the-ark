package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/config"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestOpenAPICommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer

	path := filepath.Join(t.TempDir(), "openapi.json")
	require.NoError(t, run(t.Context(), []string{"openapi", "-out", path}, http.NoBody, &stdout, &stderr))
	require.NoError(t, run(t.Context(), []string{"openapi", "-out", "-"}, http.NoBody, &stdout, &stderr))

	written, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, stdout.String(), string(written))
	assert.Empty(t, stderr.String())
}

func TestVersionCommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer

	require.NoError(t, run(t.Context(), []string{"version"}, http.NoBody, &stdout, &stderr))
	assert.Contains(t, stdout.String(), "The Ark")
}

func TestBadUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"launch"}, {"openapi", "-nope"}, {"openapi", "extra"}, {"serve", "extra"},
		{"auth"}, {"auth", "nope"}, {"auth", "reset-2fa"}, {"auth", "reset-password", "--email"},
		{"auth", "reset-2fa", "--email", "ada@example.com", "extra"},
	} {
		var stdout, stderr bytes.Buffer

		require.ErrorIs(t, run(t.Context(), args, http.NoBody, &stdout, &stderr), errUsage)
		assert.NotEmpty(t, stderr.String())
	}
}

func TestReadPassword(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ input, want string }{
		{"secret", "secret"}, {"secret\n", "secret"}, {"secret\r\n", "secret"}, {" secret \n\n", " secret \n"},
	} {
		got, err := readPassword(strings.NewReader(test.input))
		require.NoError(t, err)
		assert.Equal(t, test.want, got)
	}

	_, err := readPassword(strings.NewReader(strings.Repeat("x", maxPasswordInput+1)))
	require.Error(t, err)
}

func TestThePluginsThatComeAlong(t *testing.T) {
	t.Parallel()

	registry, err := newPlugins(config.Config{}, nil, nil, logging.Noop())
	require.NoError(t, err)
	assert.Equal(t, []domain.ConnectorKind{"proxmox", "tailscale", "grafana", "cliproxy"}, registry.ConnectorKinds())

	for _, id := range []string{"telegram", "email", "webhook"} {
		_, ok := registry.AlertChannel(id)
		assert.True(t, ok, id)
	}
}
