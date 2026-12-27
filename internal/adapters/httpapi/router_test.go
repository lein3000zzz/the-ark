package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics/prommetrics"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/httpapi"
)

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func newRouter(t *testing.T, util *observability.Utility, pingErr error) http.Handler {
	t.Helper()

	return newApp(t, util, "https://ark.example.com", pingErr)
}

func get(handler http.Handler, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody))

	return response
}

func TestHealth(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		pingErr  error
		code     int
		status   string
		database string
	}{
		"database up":   {code: http.StatusOK, status: "ok", database: "up"},
		"database down": {errors.New("dial tcp 10.0.0.9: refused"), http.StatusServiceUnavailable, "degraded", "down"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			response := get(newRouter(t, observability.NoopUtility(), test.pingErr), "/api/v1/health")

			assert.Equal(t, test.code, response.Code)
			assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			assert.NotContains(t, response.Body.String(), "10.0.0.9", "the cause must stay in the log")

			var body httpapi.HealthReport
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
			assert.Equal(t, test.status, body.Status)
			assert.Equal(t, test.database, body.Database.Status)
			assert.WithinDuration(t, time.Now(), body.Timestamp, time.Minute)
		})
	}
}

func TestMeta(t *testing.T) {
	t.Parallel()

	response := get(newRouter(t, observability.NoopUtility(), nil), "/api/v1/meta")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{
		"name": "The Ark",
		"version": "1.2.3",
		"commit": "abc123",
		"publicUrl": "https://ark.example.com",
		"auth": {"enabled": true, "setup": "pending"},
		"setup_required": true,
		"mail_configured": false
	}`, response.Body.String())
}

func TestRequestsAreCountedByRoute(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	util := observability.NewUtility(
		logging.Noop(), prommetrics.NewManager(registry, registry), observability.NoopUtility().TracerManager)
	router := newRouter(t, util, errors.New("down"))

	assert.Equal(t, http.StatusNotFound, get(router, "/api/v1/one").Code)
	assert.Equal(t, http.StatusNotFound, get(router, "/api/v1/two").Code)
	get(router, "/api/v1/meta")
	get(router, "/api/v1/health")

	exposed := get(util.MetricsManager.Handler(), "/metrics").Body.String()
	assert.Contains(t, exposed, `ark_http_operations_total{operation="unmatched",status="success"} 2`)
	assert.Contains(t, exposed, `ark_http_operations_total{operation="GET /api/v1/meta",status="success"} 1`)
	assert.Contains(t, exposed, `ark_http_operations_total{operation="GET /api/v1/health",status="error"} 1`)
	assert.Contains(t, exposed, `ark_http_operations_in_flight{operation="GET /api/v1/meta"} 0`)
}

func TestSpecIsDeterministic(t *testing.T) {
	t.Parallel()

	first, err := httpapi.Spec()
	require.NoError(t, err)

	for range 20 {
		again, err := httpapi.Spec()
		require.NoError(t, err)
		require.Equal(t, string(first), string(again))
	}

	var document struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(first, &document))
	assert.Regexp(t, `^3\.1\.`, document.OpenAPI)
	assert.Contains(t, document.Paths, "/api/v1/health")
	assert.Contains(t, document.Paths, "/api/v1/meta")
}

func TestCommittedSpecIsCurrent(t *testing.T) {
	t.Parallel()

	committed, err := os.ReadFile("../../../api/openapi.json")
	require.NoError(t, err)

	spec, err := httpapi.Spec()
	require.NoError(t, err)
	assert.Equal(t, string(spec), string(committed), "run make openapi")
}
