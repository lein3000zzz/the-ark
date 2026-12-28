package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// sessionCheckInterval is how long a stream may go on after its session has ended.
const sessionCheckInterval = time.Minute

// LiveProbe is the data of a bookmark.probe event.
type LiveProbe struct {
	BookmarkID uuid.UUID `json:"bookmark_id" format:"uuid"`
	Probe      ProbeBody `json:"probe"`
	UptimePct  *float64  `json:"uptime_24h_pct,omitempty" doc:"How much of the last 24 hours the service was up"`
}

// LiveSnapshot is the data of a connector.snapshot event.
type LiveSnapshot struct {
	ConnectorID uuid.UUID    `json:"connector_id" format:"uuid"`
	Snapshot    SnapshotBody `json:"snapshot"`
	Reason      string       `json:"reason,omitempty" doc:"Why the status is not ok"`
}

// LiveChange is the data of the events that end in changed.
type LiveChange struct {
	Action string     `json:"action" enum:"created,updated,deleted,reordered,imported"`
	ID     *uuid.UUID `json:"id,omitempty" format:"uuid" doc:"What was changed. Missing when it was all of them"`
}

// LiveResync is the data of a resync event: none.
type LiveResync struct{}

// LiveUpdate is the data of an update.changed event: none.
type LiveUpdate struct{}

// LiveAlerts is the data of an alert.changed event: none.
type LiveAlerts struct{}

// LivePlugins is the data of a plugins.changed event: none.
type LivePlugins struct{}

// LiveEvents has a field for each event of the stream: its name, and the type of its data.
type LiveEvents struct {
	BookmarkProbe     LiveProbe    `json:"bookmark.probe"`
	BookmarkChanged   LiveChange   `json:"bookmark.changed"`
	ConnectorSnapshot LiveSnapshot `json:"connector.snapshot"`
	ConnectorChanged  LiveChange   `json:"connector.changed"`
	WidgetChanged     LiveChange   `json:"widget.changed"`
	EmbedChanged      LiveChange   `json:"embed.changed"`
	UpdateChanged     LiveUpdate   `json:"update.changed" doc:"There is another release, or an update moved on: ask for the status of updates again"`
	AlertChanged      LiveAlerts   `json:"alert.changed" doc:"Something fired, is over or was muted, or a rule or channel changed: ask for the alerts again"`
	PluginsChanged    LivePlugins  `json:"plugins.changed" doc:"An external plugin was installed or removed, or it started, stopped or was changed: ask for the plugins again"`
	Resync            LiveResync   `json:"resync" doc:"Events were left out: load everything again"`
}

type searchInput struct {
	Query string `query:"q" maxLength:"100" doc:"Words that all have to be there"`
}

// SearchHit is one thing that was found.
type SearchHit struct {
	Kind     string `json:"kind" example:"bookmark" doc:"bookmark, widget, connector, or what a connector calls it"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	URL      string `json:"url" doc:"A path of the dashboard, an http or https address, or empty"`
}

// SearchReport is what was found, the best match first.
type SearchReport struct {
	Results []SearchHit `json:"results" nullable:"false"`
}

type searchOutput struct{ Body SearchReport }

func (h *handlers) registerLive() {
	schemas := h.api.OpenAPI().Components.Schemas
	events := schemas.Schema(reflect.TypeFor[LiveEvents](), true, "")

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "stream-events",
		Method:      http.MethodGet,
		Path:        basePath + "/events",
		Summary:     "What happens, as it happens",
		Description: "Server-sent events. The name of each is a field of the schema, and its data has that field's type.",
		Tags:        []string{"Live"},
		Responses: map[string]*huma.Response{"200": {
			Description: "The stream",
			Content:     map[string]*huma.MediaType{"text/event-stream": {Schema: events}},
		}},
	}), h.streamEvents)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "search",
		Method:      http.MethodGet,
		Path:        basePath + "/search",
		Summary:     "Find something by name",
		Tags:        []string{"Search"},
	}), h.search)
}

func (h *handlers) streamEvents(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
	v := visitorFrom(ctx)

	return &huma.StreamResponse{Body: func(request huma.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		stream := make(chan Event)
		go h.forward(ctx, v, h.Events.Subscribe(ctx), stream)

		r, w := humago.Unwrap(request)
		if err := h.Streams.Serve(w, r, stream); err != nil {
			h.log.Warn(ctx, "event stream failed", logging.Err(err))
		}
	}}, nil
}

// forward turns the events into what goes over the wire. It closes the stream when ctx ends or
// when the session has: whoever is signed out must not go on listening.
func (h *handlers) forward(ctx context.Context, v visitor, events <-chan domain.Event, stream chan<- Event) {
	defer close(stream)

	ticker := time.NewTicker(sessionCheckInterval)
	defer ticker.Stop()

	for {
		var next Event

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Any error ends it. The page connects again and hears the reason.
			if _, err := h.Auth.Authenticate(ctx, v.client, v.session); err != nil {
				return
			}

			continue
		case event, open := <-events:
			if !open {
				return
			}

			var err error
			if next, err = liveEvent(event); err != nil {
				h.log.Error(ctx, "cannot send an event", "event", string(event.Kind), logging.Err(err))

				continue
			}
		}

		select {
		case stream <- next:
		case <-ctx.Done():
			return
		}
	}
}

func liveEvent(event domain.Event) (Event, error) {
	var data any = LiveResync{}

	switch {
	case event.Snapshot != nil && event.Snapshot.SourceKind == domain.SourceBookmark:
		data = LiveProbe{BookmarkID: event.Snapshot.SourceID, Probe: probeBody(*event.Snapshot), UptimePct: event.UptimePct}
	case event.Snapshot != nil:
		data = LiveSnapshot{
			ConnectorID: event.Snapshot.SourceID, Snapshot: *snapshotBody(*event.Snapshot), Reason: event.Reason,
		}
	case event.Change != nil:
		change := LiveChange{Action: string(event.Change.Action)}
		if event.Change.ID != uuid.Nil {
			change.ID = &event.Change.ID
		}

		data = change
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return Event{}, fmt.Errorf("encode event: %w", err)
	}

	return Event{ID: strconv.FormatUint(event.ID, 10), Name: string(event.Kind), Data: raw}, nil
}

func (h *handlers) search(ctx context.Context, in *searchInput) (*searchOutput, error) {
	found, err := h.Search.Find(ctx, in.Query)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &searchOutput{Body: SearchReport{Results: make([]SearchHit, len(found))}}
	for i, item := range found {
		out.Body.Results[i] = SearchHit{Kind: item.Kind, Title: item.Title, Subtitle: item.Subtitle, URL: item.URL}
	}

	return out, nil
}
