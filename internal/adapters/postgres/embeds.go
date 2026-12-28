package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// embedsLock is another of the advisory locks.
const embedsLock = 0x61726b5f656d6264

// LockEmbeds waits for its turn and keeps it until the transaction ends.
func (s *Store) LockEmbeds(ctx context.Context) error { return s.queries.TakeLock(ctx, embedsLock) }

// Embeds lists the embeds, the oldest first.
func (s *Store) Embeds(ctx context.Context) ([]domain.Embed, error) {
	return all(toEmbed)(s.queries.ListEmbeds(ctx))
}

// Embed finds an embed by its ID.
func (s *Store) Embed(ctx context.Context, id uuid.UUID) (domain.Embed, error) {
	return found(toEmbed)(s.queries.GetEmbed(ctx, id))
}

// EmbedByToken finds an embed by its token.
func (s *Store) EmbedByToken(ctx context.Context, token string) (domain.Embed, error) {
	return found(toEmbed)(s.queries.GetEmbedByToken(ctx, token))
}

// CreateEmbed stores a new embed.
func (s *Store) CreateEmbed(ctx context.Context, e domain.Embed) (domain.Embed, error) {
	config, err := embedConfig(e)
	if err != nil {
		return domain.Embed{}, err
	}

	return found(toEmbed)(s.queries.CreateEmbed(ctx, sqlcgen.CreateEmbedParams{
		ID:             e.ID,
		Token:          e.Token,
		Title:          e.Title,
		Kind:           string(e.Kind),
		SourceID:       optionalID(e.SourceID),
		Config:         config,
		AllowedOrigins: append([]string{}, e.AllowedOrigins...),
		Enabled:        e.Enabled,
	}))
}

// UpdateEmbed replaces everything but the kind and the token.
func (s *Store) UpdateEmbed(ctx context.Context, e domain.Embed) (domain.Embed, error) {
	config, err := embedConfig(e)
	if err != nil {
		return domain.Embed{}, err
	}

	return found(toEmbed)(s.queries.UpdateEmbed(ctx, sqlcgen.UpdateEmbedParams{
		ID:             e.ID,
		Title:          e.Title,
		SourceID:       optionalID(e.SourceID),
		Config:         config,
		AllowedOrigins: append([]string{}, e.AllowedOrigins...),
		Enabled:        e.Enabled,
	}))
}

// SetEmbedToken replaces an embed's token.
func (s *Store) SetEmbedToken(ctx context.Context, id uuid.UUID, token string) (domain.Embed, error) {
	return found(toEmbed)(s.queries.SetEmbedToken(ctx, sqlcgen.SetEmbedTokenParams{ID: id, Token: token}))
}

// DeleteEmbed removes an embed.
func (s *Store) DeleteEmbed(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteEmbed(ctx, id))
}

func embedConfig(e domain.Embed) (json.RawMessage, error) {
	raw, err := json.Marshal(e.Config)
	if err != nil {
		return nil, fmt.Errorf("encode embed: %w", err)
	}

	return raw, nil
}

// optionalID is NULL for an ID that is not there.
func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}

	return &id
}

func toEmbed(row sqlcgen.Embed) domain.Embed {
	embed := domain.Embed{
		ID:             row.ID,
		Token:          row.Token,
		Title:          row.Title,
		Kind:           domain.EmbedKind(row.Kind),
		AllowedOrigins: row.AllowedOrigins,
		Enabled:        row.Enabled,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}

	if row.SourceID != nil {
		embed.SourceID = *row.SourceID
	}

	// A damaged config is an empty one, which shows the least.
	if err := json.Unmarshal(row.Config, &embed.Config); err != nil {
		embed.Config = domain.EmbedConfig{}
	}

	return embed
}
