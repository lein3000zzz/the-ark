package storetest

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func testEmbeds(t *testing.T, store ports.Store) {
	ctx, source := t.Context(), uuid.New()
	token := func(letter string) string { return strings.Repeat(letter, domain.EmbedTokenLength) }

	embed, err := store.CreateEmbed(ctx, domain.Embed{
		ID: uuid.New(), Token: token("a"), Title: "Films", Kind: domain.EmbedBookmarkStatus, SourceID: source,
		Config: domain.EmbedConfig{BadgeLabel: "Films", ShowLinks: true}, Enabled: true,
		AllowedOrigins: []string{"https://b.example.com", "https://a.example.com"},
	})
	require.NoError(t, err)
	assert.False(t, embed.CreatedAt.IsZero())
	assert.Equal(t, source, embed.SourceID)

	plain, err := store.CreateEmbed(ctx, domain.Embed{
		ID: uuid.New(), Token: token("b"), Title: "Health", Kind: domain.EmbedSystemHealth,
	})
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, plain.SourceID)
	assert.Equal(t, []string{}, plain.AllowedOrigins, "none is an empty list")
	assert.Equal(t, domain.EmbedConfig{}, plain.Config)
	assert.False(t, plain.Enabled)

	for name, twice := range map[string]domain.Embed{
		"ID":    {ID: embed.ID, Token: token("c"), Kind: domain.EmbedSystemHealth},
		"token": {ID: uuid.New(), Token: embed.Token, Kind: domain.EmbedSystemHealth},
	} {
		_, err = store.CreateEmbed(ctx, twice)
		require.Error(t, err, "one embed for each %s", name)
	}

	listed, err := store.Embeds(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []uuid.UUID{embed.ID, plain.ID}, []uuid.UUID{listed[0].ID, listed[1].ID}, "the oldest first")
	assert.Equal(t, embed.Config, listed[0].Config)
	assert.Equal(t, embed.AllowedOrigins, listed[0].AllowedOrigins, "in the order they were entered")

	changed := embed
	changed.Kind, changed.Token, changed.Title = domain.EmbedSystemHealth, token("x"), "changed"
	changed.SourceID, changed.Config, changed.AllowedOrigins, changed.Enabled = uuid.Nil, domain.EmbedConfig{}, nil, false

	saved, err := store.UpdateEmbed(ctx, changed)
	require.NoError(t, err)
	assert.Equal(t, domain.EmbedBookmarkStatus, saved.Kind, "the kind stays")
	assert.Equal(t, embed.Token, saved.Token, "the token stays")
	assert.Equal(t, "changed", saved.Title)
	assert.Equal(t, uuid.Nil, saved.SourceID)
	assert.Equal(t, domain.EmbedConfig{}, saved.Config)
	assert.Equal(t, []string{}, saved.AllowedOrigins)
	assert.False(t, saved.Enabled)

	byToken, err := store.EmbedByToken(ctx, embed.Token)
	require.NoError(t, err)
	assert.Equal(t, embed.ID, byToken.ID, "also one that is turned off")

	_, err = store.SetEmbedToken(ctx, embed.ID, plain.Token)
	require.Error(t, err, "that one is taken")

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockEmbeds(ctx); err != nil {
			return err
		}

		rotated, err := tx.SetEmbedToken(ctx, embed.ID, token("d"))
		assert.Equal(t, token("d"), rotated.Token)
		assert.Equal(t, "changed", rotated.Title)

		return err
	}))

	_, err = store.EmbedByToken(ctx, embed.Token)
	require.ErrorIs(t, err, domain.ErrNotFound, "the old token is of no use")

	saved, err = store.Embed(ctx, embed.ID)
	require.NoError(t, err)
	assert.Equal(t, token("d"), saved.Token)

	require.NoError(t, store.DeleteEmbed(ctx, embed.ID))
	require.ErrorIs(t, store.DeleteEmbed(ctx, embed.ID), domain.ErrNotFound)

	_, err = store.Embed(ctx, embed.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.EmbedByToken(ctx, token("d"))
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.UpdateEmbed(ctx, embed)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.SetEmbedToken(ctx, embed.ID, token("e"))
	require.ErrorIs(t, err, domain.ErrNotFound)
}
