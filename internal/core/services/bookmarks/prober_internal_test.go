package bookmarks

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// A body that is looked into may take as long as the whole probe, and no longer.
func TestABodyIsWaitedForAsLongAsTheProbeMayTake(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("canary, and then"))
		_ = http.NewResponseController(w).Flush()

		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	prober := NewProber()
	prober.timeout = 100 * time.Millisecond

	result := prober.Probe(t.Context(), domain.Bookmark{
		URL: server.URL, Probe: domain.Probe{Type: domain.ProbeHTTP},
		ProbeAssertions: domain.ProbeAssertions{BodyContains: "canary"},
	})
	assert.Equal(t, domain.StatusError, result.Status)
	assert.Equal(t, "the answer did not end in time", result.Reason)
	assert.Equal(t, result.Reason, result.AssertionError)
	assert.Equal(t, http.StatusOK, result.HTTPStatus)
	require.NotNil(t, result.AssertionsPassed)
	assert.False(t, *result.AssertionsPassed)
}

// The usual drain is short. A slow body that is looked into may take longer.
func TestASlowBodyIsNotCutOff(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()

		select {
		case <-time.After(100 * time.Millisecond):
			_, _ = w.Write([]byte("ready"))
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)

	prober := NewProber()
	prober.drain = time.Millisecond

	result := prober.Probe(t.Context(), domain.Bookmark{
		URL: server.URL, Probe: domain.Probe{Type: domain.ProbeHTTP},
		ProbeAssertions: domain.ProbeAssertions{BodyContains: "ready"},
	})
	assert.Equal(t, domain.StatusOK, result.Status, result.Reason)
	require.NotNil(t, result.LatencyMS)
	assert.Less(t, *result.LatencyMS, 100, "measured to the headers")
}

func TestALongAnswer(t *testing.T) {
	t.Parallel()

	limit := 100
	want := domain.ProbeAssertions{MaxLatencyMS: &limit}

	assert.Empty(t, unexpected(answer{status: 200, latencyMS: 100}, want))
	assert.Equal(t, []string{"took 101 ms, expected at most 100 ms"}, unexpected(answer{status: 200, latencyMS: 101}, want))
}
