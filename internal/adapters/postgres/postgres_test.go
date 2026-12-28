package postgres_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
)

// Needs a throwaway database: make test-db starts one.
func TestMigrateAndSettings(t *testing.T) {
	url := os.Getenv("ARK_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ARK_TEST_DATABASE_URL is not set")
	}

	ctx := t.Context()

	db, err := postgres.Connect(ctx, url)
	require.NoError(t, err)
	t.Cleanup(db.Close)

	_, err = db.Migrate(ctx)
	require.NoError(t, err)

	again, err := db.Migrate(ctx)
	require.NoError(t, err)
	assert.Empty(t, again, "a second run has nothing to apply")

	tx, err := db.Pool().Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(t.Context()) })

	queries := sqlcgen.New(tx)

	_, err = queries.GetSetting(ctx, "test.missing")
	require.ErrorIs(t, err, pgx.ErrNoRows)

	for _, value := range []string{`{"a": 1}`, `{"a": 2}`} {
		saved, err := queries.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
			Key: "test.key", Value: json.RawMessage(value),
		})
		require.NoError(t, err)
		assert.JSONEq(t, value, string(saved.Value))
		assert.False(t, saved.UpdatedAt.IsZero())
	}

	deleted, err := queries.DeleteSetting(ctx, "test.key")
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
}

// After an update that was rolled back, the version before runs on a schema that is newer than
// what it knows.
func TestMigrateOnANewerSchema(t *testing.T) {
	t.Parallel()

	db := openEmpty(t)

	_, err := db.Pool().Exec(t.Context(), "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)")
	require.NoError(t, err)

	applied, err := db.Migrate(t.Context())
	require.NoError(t, err)
	assert.Empty(t, applied)
}
