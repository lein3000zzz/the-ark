package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const embedsPath = basePath + "/embeds"

var embedsTag = []string{"Embeds"}

// EmbedConfig is what an embed shows, and what it may give away.
type EmbedConfig struct {
	BadgeLabel     string         `json:"badge_label,omitempty" maxLength:"60" doc:"The left side of the badge, instead of the usual one"`
	GroupName      string         `json:"group_name,omitempty" maxLength:"100" doc:"For bookmarks: the only group to show"`
	QueryID        string         `json:"query_id,omitempty" maxLength:"64" doc:"For the kinds that show one metric: its id in the config of the connector"`
	ShowNames      bool           `json:"show_names,omitempty" doc:"For the kinds that have it: also show machines by name"`
	ShowLinks      bool           `json:"show_links,omitempty" doc:"For bookmarks and bookmark_status: also show where they lead"`
	ShowAlertNames bool           `json:"show_alert_names,omitempty" doc:"For the kinds that have it: also show the names of the alerts that fire"`
	Fields         map[string]any `json:"fields,omitempty" doc:"The other config_fields of a kind that a plugin brings"`
}

// EmbedSettings replaces what an embed shows and who may frame it. Its kind stays.
type EmbedSettings struct {
	Title          string      `json:"title" minLength:"1" maxLength:"100"`
	SourceID       *uuid.UUID  `json:"source_id,omitempty" format:"uuid" doc:"The bookmark or the connector it is about. system_health and bookmarks have none"`
	Config         EmbedConfig `json:"config,omitempty"`
	AllowedOrigins []string    `json:"allowed_origins,omitempty" nullable:"false" maxItems:"20" doc:"The sites that may frame it, such as https://example.com. None means any"`
	Enabled        *bool       `json:"enabled,omitempty" doc:"Whether strangers can see it, which they can unless this says otherwise"`
}

func (r EmbedSettings) embed(id uuid.UUID, kind string) domain.Embed {
	embed := domain.Embed{
		ID:             id,
		Kind:           domain.EmbedKind(kind),
		Title:          r.Title,
		Config:         domain.EmbedConfig(r.Config),
		AllowedOrigins: r.AllowedOrigins,
		Enabled:        r.Enabled == nil || *r.Enabled,
	}

	if r.SourceID != nil {
		embed.SourceID = *r.SourceID
	}

	return embed
}

// EmbedRequest is a new embed.
type EmbedRequest struct {
	Kind string `json:"kind" pattern:"^[a-z][a-z0-9_-]{1,31}$" patternDescription:"the name of a kind" doc:"system_health, bookmarks, bookmark_status, or one of the embed_specs of a plugin"`

	EmbedSettings
}

// EmbedBody is an embed as an admin sees it, with the token that its address ends with.
type EmbedBody struct {
	ID             uuid.UUID   `json:"id" format:"uuid"`
	Token          string      `json:"token" doc:"The embed is at /embed/{token}, and its badge at /badge/{token}.svg"`
	Title          string      `json:"title"`
	Kind           string      `json:"kind"`
	SourceID       *uuid.UUID  `json:"source_id" format:"uuid" doc:"The bookmark or the connector it is about, which may be gone"`
	Config         EmbedConfig `json:"config"`
	AllowedOrigins []string    `json:"allowed_origins" nullable:"false"`
	Enabled        bool        `json:"enabled"`
	CreatedAt      time.Time   `json:"created_at"`
	UpdatedAt      time.Time   `json:"updated_at"`
}

type embedOutput struct{ Body EmbedBody }

// EmbedList is the embeds, the oldest first.
type EmbedList struct {
	Embeds []EmbedBody `json:"embeds" nullable:"false"`
}

type embedsOutput struct{ Body EmbedList }

func (h *handlers) registerEmbeds() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-embeds",
		Method:      http.MethodGet,
		Path:        embedsPath,
		Summary:     "The widgets for other pages",
		Tags:        embedsTag,
	}), h.listEmbeds)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-embed",
		Method:        http.MethodPost,
		Path:          embedsPath,
		Summary:       "Add an embed",
		Tags:          embedsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createEmbed)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-embed",
		Method:      http.MethodGet,
		Path:        embedsPath + "/{id}",
		Summary:     "An embed",
		Tags:        embedsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.getEmbed)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-embed",
		Method:      http.MethodPut,
		Path:        embedsPath + "/{id}",
		Summary:     "Change an embed",
		Description: "Its kind and its address stay.",
		Tags:        embedsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateEmbed)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-embed",
		Method:        http.MethodDelete,
		Path:          embedsPath + "/{id}",
		Summary:       "Remove an embed",
		Tags:          embedsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteEmbed)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "rotate-embed",
		Method:      http.MethodPost,
		Path:        embedsPath + "/{id}/rotate",
		Summary:     "Give an embed another address",
		Description: "The old one ends at once, also for the pages that have it open.",
		Tags:        embedsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.rotateEmbed)
}

func embedBody(embed domain.Embed) EmbedBody {
	body := EmbedBody{
		ID:             embed.ID,
		Token:          embed.Token,
		Title:          embed.Title,
		Kind:           string(embed.Kind),
		Config:         EmbedConfig(embed.Config),
		AllowedOrigins: append([]string{}, embed.AllowedOrigins...),
		Enabled:        embed.Enabled,
		CreatedAt:      embed.CreatedAt,
		UpdatedAt:      embed.UpdatedAt,
	}

	if embed.SourceID != uuid.Nil {
		body.SourceID = &embed.SourceID
	}

	return body
}

func (h *handlers) listEmbeds(ctx context.Context, _ *struct{}) (*embedsOutput, error) {
	list, err := h.Embeds.List(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &embedsOutput{Body: EmbedList{Embeds: make([]EmbedBody, len(list))}}
	for i, embed := range list {
		out.Body.Embeds[i] = embedBody(embed)
	}

	return out, nil
}

func (h *handlers) createEmbed(ctx context.Context, in *struct{ Body EmbedRequest }) (*embedOutput, error) {
	embed, err := h.Embeds.Create(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.embed(uuid.Nil, in.Body.Kind))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &embedOutput{Body: embedBody(embed)}, nil
}

func (h *handlers) getEmbed(ctx context.Context, in *idInput) (*embedOutput, error) {
	embed, err := h.Embeds.Get(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &embedOutput{Body: embedBody(embed)}, nil
}

func (h *handlers) updateEmbed(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body EmbedSettings
},
) (*embedOutput, error) {
	embed, err := h.Embeds.Update(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.embed(in.ID, ""))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &embedOutput{Body: embedBody(embed)}, nil
}

func (h *handlers) deleteEmbed(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Embeds.Delete(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) rotateEmbed(ctx context.Context, in *idInput) (*embedOutput, error) {
	embed, err := h.Embeds.RotateToken(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &embedOutput{Body: embedBody(embed)}, nil
}
