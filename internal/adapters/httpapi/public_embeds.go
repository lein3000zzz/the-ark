package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
)

const (
	publicPath = basePath + "/public"
	// badgePath is outside of the API's own, for a short address in somebody's README.
	badgePath = "/badge"

	svgType  = "image/svg+xml"
	svgEnd   = ".svg"
	badgeCSP = "default-src 'none'; style-src 'unsafe-inline'"
)

var publicTag = []string{"Public"}

// EmbedView is an embed as a stranger sees it: only what the core lets out.
type EmbedView embeds.View

// EmbedGone is the data of a gone event: none.
type EmbedGone struct{}

// EmbedEvents has a field for each event of an embed's stream: its name, and the type of its data.
type EmbedEvents struct {
	Embed EmbedView `json:"embed" doc:"What is on the embed now"`
	Gone  EmbedGone `json:"gone" doc:"The address is of no use any more. The stream ends"`
}

type tokenInput struct {
	Token string `path:"token" doc:"The secret part of the embed's address"`
}

type embedViewOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         EmbedView
}

type badgeInput struct {
	File  string `path:"file" example:"token.svg" doc:"The embed's token, followed by .svg"`
	Style string `query:"style" doc:"stark, which is the usual one, or soft"`
	Theme string `query:"theme" doc:"dark, which is the usual one, light, or auto"`
	Label string `query:"label" doc:"The left side, instead of the usual one"`
}

type badgeOutput struct {
	ContentType           string `header:"Content-Type"`
	CacheControl          string `header:"Cache-Control"`
	ContentTypeOptions    string `header:"X-Content-Type-Options"`
	ContentSecurityPolicy string `header:"Content-Security-Policy"`
	Body                  []byte
}

// registerPublicEmbeds adds what works without a session. Each asks for a token instead, and
// says the same about one that is wrong and about an embed that is turned off.
func (h *handlers) registerPublicEmbeds() {
	events := h.api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[EmbedEvents](), true, "")
	errors := []int{http.StatusNotFound, http.StatusTooManyRequests}

	huma.Register(h.api, huma.Operation{
		OperationID: "get-public-embed",
		Method:      http.MethodGet,
		Path:        publicPath + "/embeds/{token}",
		Summary:     "What is on an embed",
		Description: "For whoever has its token. Names, addresses and the reasons of failures are left out.",
		Tags:        publicTag,
		Errors:      errors,
	}, h.publicEmbed)

	huma.Register(h.api, huma.Operation{
		OperationID: "stream-public-embed",
		Method:      http.MethodGet,
		Path:        publicPath + "/embeds/{token}/events",
		Summary:     "What is on an embed, as it changes",
		Description: "Server-sent events. The name of each is a field of the schema, and its data has that field's type. " +
			"The first comes at once. The stream ends when the embed is turned off or deleted, or gets another token.",
		Tags:   publicTag,
		Errors: errors,
		Responses: map[string]*huma.Response{"200": {
			Description: "The stream",
			Content:     map[string]*huma.MediaType{"text/event-stream": {Schema: events}},
		}},
	}, h.streamPublicEmbed)

	for _, route := range []struct{ id, path string }{
		{"get-badge", badgePath}, {"get-public-badge", publicPath + "/badges"},
	} {
		huma.Register(h.api, huma.Operation{
			OperationID: route.id,
			Method:      http.MethodGet,
			Path:        route.path + "/{file}",
			Summary:     "An embed as a small picture",
			Tags:        publicTag,
			Errors:      errors,
			Responses: map[string]*huma.Response{"200": {
				Description: "The picture",
				Content:     map[string]*huma.MediaType{svgType: {Schema: &huma.Schema{Type: huma.TypeString}}},
			}},
		}, h.badge)
	}
}

func (h *handlers) publicEmbed(ctx context.Context, in *tokenInput) (*embedViewOutput, error) {
	if err := h.strangers.take(ClientInfoFrom(ctx).RealIP); err != nil {
		return nil, h.answer(ctx, err)
	}

	view, err := h.Embeds.View(ctx, in.Token)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &embedViewOutput{CacheControl: noStore, Body: EmbedView(view)}, nil
}

func (h *handlers) badge(ctx context.Context, in *badgeInput) (*badgeOutput, error) {
	if err := h.strangers.take(ClientInfoFrom(ctx).RealIP); err != nil {
		return nil, h.answer(ctx, err)
	}

	token, ok := strings.CutSuffix(in.File, svgEnd)
	if !ok {
		return nil, h.answer(ctx, domain.ErrNotFound)
	}

	picture, err := h.Embeds.Badge(ctx, token, embeds.BadgeLook{Style: in.Style, Theme: in.Theme, Label: in.Label})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &badgeOutput{
		ContentType:           svgType + "; charset=utf-8",
		CacheControl:          "public, max-age=30",
		ContentTypeOptions:    "nosniff",
		ContentSecurityPolicy: badgeCSP,
		Body:                  picture,
	}, nil
}

func (h *handlers) streamPublicEmbed(ctx context.Context, in *tokenInput) (*huma.StreamResponse, error) {
	address := ClientInfoFrom(ctx).RealIP
	if err := h.strangers.take(address); err != nil {
		return nil, h.answer(ctx, err)
	}

	ctx, cancel := context.WithCancel(ctx)

	// Before the answer begins, which is a 404 for a token that is wrong. Such a one does not
	// count as a stream.
	updates, err := h.Embeds.Watch(ctx, in.Token)
	if err != nil {
		cancel()

		return nil, h.answer(ctx, err)
	}

	leave, err := h.strangers.openStream(address)
	if err != nil {
		cancel()

		return nil, h.answer(ctx, err)
	}

	context.AfterFunc(ctx, leave)

	return &huma.StreamResponse{Body: func(request huma.Context) {
		defer cancel()

		stream := make(chan Event)
		go h.forwardViews(ctx, updates, stream)

		r, w := humago.Unwrap(request)
		if err := h.Streams.Serve(w, r, stream); err != nil {
			h.log.Warn(ctx, "embed stream failed", logging.Err(err))
		}
	}}, nil
}

// forwardViews turns the updates into what goes over the wire. It closes the stream when they end,
// which they do with the embed.
func (h *handlers) forwardViews(ctx context.Context, updates <-chan embeds.Update, stream chan<- Event) {
	defer close(stream)

	for update := range updates {
		event := Event{Name: "gone", Data: []byte("{}")}

		if !update.Gone {
			raw, err := json.Marshal(EmbedView(update.View))
			if err != nil {
				h.log.Error(ctx, "cannot send an embed", logging.Err(err))

				return
			}

			event = Event{Name: "embed", Data: raw}
		}

		select {
		case stream <- event:
		case <-ctx.Done():
			return
		}
	}
}
