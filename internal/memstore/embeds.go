package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// LockEmbeds has nothing to wait for, as transactions run one after another.
func (m *Store) LockEmbeds(context.Context) error { return nil }

// Embeds lists the embeds, the oldest first.
func (m *Store) Embeds(context.Context) ([]domain.Embed, error) {
	defer m.lock()()

	return slices.SortedFunc(maps.Values(m.s.embeds), func(a, b domain.Embed) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	}), nil
}

// Embed finds an embed by its ID.
func (m *Store) Embed(_ context.Context, id uuid.UUID) (domain.Embed, error) {
	defer m.lock()()

	return get(m.s.embeds, id)
}

// EmbedByToken finds an embed by its token.
func (m *Store) EmbedByToken(_ context.Context, token string) (domain.Embed, error) {
	defer m.lock()()

	for _, embed := range m.s.embeds {
		if embed.Token == token {
			return embed, nil
		}
	}

	return domain.Embed{}, domain.ErrNotFound
}

// tokenTaken says whether another embed than the one with an ID has a token.
func (m *Store) tokenTaken(token string, id uuid.UUID) bool {
	for _, embed := range m.s.embeds {
		if embed.Token == token && embed.ID != id {
			return true
		}
	}

	return false
}

// CreateEmbed stores a new embed.
func (m *Store) CreateEmbed(_ context.Context, embed domain.Embed) (domain.Embed, error) {
	defer m.lock()()

	if _, ok := m.s.embeds[embed.ID]; ok || m.tokenTaken(embed.Token, embed.ID) {
		return domain.Embed{}, errDuplicate
	}

	embed.AllowedOrigins = append([]string{}, embed.AllowedOrigins...)
	embed.CreatedAt = time.Now()
	embed.UpdatedAt = embed.CreatedAt
	m.s.embeds[embed.ID] = embed

	return embed, nil
}

// UpdateEmbed replaces everything but the kind and the token.
func (m *Store) UpdateEmbed(_ context.Context, embed domain.Embed) (domain.Embed, error) {
	defer m.lock()()

	saved, err := get(m.s.embeds, embed.ID)
	if err != nil {
		return domain.Embed{}, err
	}

	saved.Title, saved.SourceID, saved.Config = embed.Title, embed.SourceID, embed.Config
	saved.AllowedOrigins, saved.Enabled = append([]string{}, embed.AllowedOrigins...), embed.Enabled
	saved.UpdatedAt = time.Now()
	m.s.embeds[saved.ID] = saved

	return saved, nil
}

// SetEmbedToken replaces an embed's token.
func (m *Store) SetEmbedToken(_ context.Context, id uuid.UUID, token string) (domain.Embed, error) {
	defer m.lock()()

	saved, err := get(m.s.embeds, id)
	if err != nil {
		return domain.Embed{}, err
	}

	if m.tokenTaken(token, id) {
		return domain.Embed{}, errDuplicate
	}

	saved.Token, saved.UpdatedAt = token, time.Now()
	m.s.embeds[id] = saved

	return saved, nil
}

// DeleteEmbed removes an embed.
func (m *Store) DeleteEmbed(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	return remove(m.s.embeds, id)
}
