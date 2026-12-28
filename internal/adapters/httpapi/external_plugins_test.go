package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without a directory for them there are no external plugins, and everything says so. What happens with one
// is in cmd/ark/external_plugin_test.go.
func TestExternalPluginsWithoutADirectory(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	owner := a.tailnet()
	owner.setUp(t)

	list := decode(t, owner.do(http.MethodGet, "/plugins/external", nil))
	assert.Equal(t, []any{}, list["plugins"])
	assert.Equal(t, false, list["host"].(object)["plugins_dir_configured"])
	assert.InDelta(t, 50*1024*1024, list["host"].(object)["max_bundle_bytes"], 0)

	for _, path := range []string{"/plugins/external/scan", "/plugins/external/install"} {
		response := owner.do(http.MethodPost, path, nil)
		require.Equal(t, http.StatusUnprocessableEntity, response.Code, path)
		assert.Contains(t, decode(t, response)["detail"], "ARK_PLUGINS_DIR", path)
	}

	for _, action := range []string{"enable", "disable", "restart"} {
		assert.Equal(t, http.StatusNotFound, owner.do(http.MethodPost, "/plugins/external/weather/"+action, nil).Code, action)
	}

	assert.Equal(t, http.StatusNotFound,
		owner.do(http.MethodPost, "/plugins/external/weather/approve", object{"permissions": []string{}}).Code)
	assert.Equal(t, http.StatusUnprocessableEntity,
		owner.do(http.MethodPost, "/plugins/external/weather/approve", object{"permissions": []string{"root"}}).Code)
	assert.Equal(t, http.StatusNotFound, owner.do(http.MethodDelete, "/plugins/external/weather", nil).Code)
}
