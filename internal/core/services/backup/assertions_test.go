package backup_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestAssertionsAreKept(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	limit := 1500
	want := domain.ProbeAssertions{
		ExpectedStatuses: []int{200, 401}, BodyContains: "ready: yes #1", BodyNotContains: "- down",
		JSONPath: "checks.0.ok", JSONOp: domain.JSONEq, JSONValue: "true", HeaderName: "X-Role", HeaderContains: "primary",
		MaxLatencyMS: &limit,
	}

	saved, err := from.bookmarks.Create(t.Context(), domain.Client{}, from.user.ID, domain.Bookmark{
		Title: "Films", URL: "https://films.example.com", Probe: domain.Probe{Type: domain.ProbeHTTP}, ProbeAssertions: want,
	})
	require.NoError(t, err)

	file := from.export(t)
	assert.Contains(t, file, "    assertions:\n      expected_statuses: [200, 401]\n")

	_, err = to.apply(t, file)
	require.NoError(t, err)

	imported, err := to.store.Bookmark(t.Context(), saved.ID)
	require.NoError(t, err)
	assert.Equal(t, want, imported.ProbeAssertions)
	assert.Equal(t, content(t, file), content(t, to.export(t)))
}

func TestBookmarksWithoutAssertions(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fill(t)
	assert.NotContains(t, f.export(t), "assertions")

	id := uuid.New()
	entry := "version: 1\nbookmarks:\n  - id: " + id.String() + "\n    title: NAS\n    url: https://nas.example.com\n"

	// A value that is not in quotes is text all the same.
	_, err := f.apply(t, entry+"    assertions: {json_path: healthy, json_op: eq, json_value: true}\n")
	require.NoError(t, err)

	saved, err := f.store.Bookmark(t.Context(), id)
	require.NoError(t, err)
	assert.Equal(t, domain.ProbeAssertions{JSONPath: "healthy", JSONOp: domain.JSONEq, JSONValue: "true"}, saved.ProbeAssertions)

	// The file replaces what is here, also with nothing.
	_, err = f.apply(t, entry)
	require.NoError(t, err)

	saved, err = f.store.Bookmark(t.Context(), id)
	require.NoError(t, err)
	assert.True(t, saved.ProbeAssertions.IsZero())

	for _, bad := range []string{"{expected_statuses: [99]}", "{json_path: a..b}", "{unknown: x}", "{max_latency_ms: 0}"} {
		var invalid *domain.InvalidError

		_, err = f.apply(t, entry+"    assertions: "+bad+"\n")
		require.ErrorAs(t, err, &invalid, bad)
	}
}
