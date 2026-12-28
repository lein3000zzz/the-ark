package telemetry_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

// Plugins get their credentials as JSON, and may well print them like that.
func TestSecretsAreHiddenAsJSONToo(t *testing.T) {
	t.Parallel()

	secret, err := json.Marshal(map[string]string{"password": `hunter2&<x>"y\z`})
	require.NoError(t, err)

	for _, text := range []string{string(secret), `{"password":"hunter2&<x>\"y\\z"}`, `hunter2&<x>"y\z`, "hunter2%26%3Cx%3E%22y%5Cz"} {
		hidden := telemetry.HideSecret("it said "+text, secret)
		assert.Contains(t, hidden, "[hidden]", text)
		assert.NotContains(t, hidden, "hunter2", text)
	}
}
