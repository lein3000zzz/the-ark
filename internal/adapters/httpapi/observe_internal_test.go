package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func observed(t *testing.T, handler http.HandlerFunc) http.Handler {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /test", handler)

	observer, err := newObserver(observability.NoopUtility(), mux)
	require.NoError(t, err)

	return observer.handler()
}

func TestPanicBecomesServerError(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	observed(t, func(http.ResponseWriter, *http.Request) { panic("secret detail") }).
		ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", http.NoBody))

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.NotContains(t, response.Body.String(), "secret detail")
}

func TestPanicBreaksAStartedResponse(t *testing.T) {
	t.Parallel()

	tests := map[string]http.HandlerFunc{
		"after writing": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("half"))
			panic("boom")
		},
		"on purpose": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	}

	for name, handler := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
				observed(t, handler).
					ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", http.NoBody))
			})
		})
	}
}

// Only a tailnet device may continue its own trace here.
func TestTracePropagation(t *testing.T) {
	t.Parallel()

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"

	provider := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = provider.Shutdown(t.Context()) })

	for name, test := range map[string]struct {
		peer, header string
		continued    bool
	}{
		"from the tailnet":            {peer: tailnetUser, header: "X-Nothing", continued: true},
		"from the internet, directly": {peer: publicUser, header: "X-Nothing"},
		"from the internet, tunneled": {peer: tunnel, header: "X-Nothing"},
		"with Cloudflare's headers":   {peer: tailnetUser, header: "CF-Ray"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var seen trace.SpanContext

			mux := http.NewServeMux()
			mux.HandleFunc("GET /test", func(_ http.ResponseWriter, r *http.Request) {
				seen = trace.SpanContextFromContext(r.Context())
			})

			observer, err := newObserver(observability.NoopUtility(), mux, otelhttp.WithTracerProvider(provider))
			require.NoError(t, err)

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", http.NoBody)
			request.RemoteAddr = test.peer + ":50000"
			request.Header.Set("Traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
			request.Header.Set(test.header, "x")

			testClassifier().middleware(observer.handler()).ServeHTTP(httptest.NewRecorder(), request)

			assert.True(t, seen.IsValid())
			assert.Equal(t, test.continued, seen.TraceID().String() == traceID)
		})
	}
}
