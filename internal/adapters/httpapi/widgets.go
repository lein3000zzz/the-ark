package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const widgetsPath = basePath + "/widgets"

var widgetsTag = []string{"Widgets"}

// WidgetRequest is a new widget.
type WidgetRequest struct {
	Kind    string         `json:"kind" pattern:"^[a-z][a-z0-9_-]{1,31}$" patternDescription:"the name of a kind" doc:"system_health, bookmarks, connector_summary, or one of the widget_specs of a plugin"`
	Title   string         `json:"title" minLength:"1" maxLength:"100"`
	Config  map[string]any `json:"config,omitempty" doc:"What the widget shows. The fields depend on its kind"`
	ColSpan int            `json:"col_span,omitempty" minimum:"1" maximum:"4" doc:"Its width in the four columns of older versions. grid_w goes before it"`
	GridPlace
}

// WidgetPatchRequest replaces what a widget shows. Its kind stays.
type WidgetPatchRequest struct {
	Title   string         `json:"title" minLength:"1" maxLength:"100"`
	Config  map[string]any `json:"config,omitempty"`
	ColSpan int            `json:"col_span,omitempty" minimum:"1" maximum:"4" doc:"Its width in the four columns of older versions. The one it has keeps its width on the grid"`
	GridPlace
}

// GridPlace is where a widget is wanted on the grid. What is left out is not said.
type GridPlace struct {
	GridX *int `json:"grid_x,omitempty" minimum:"0" maximum:"10" doc:"The first of the twelve columns it takes, from 0"`
	GridY *int `json:"grid_y,omitempty" minimum:"0" maximum:"10000" doc:"The first row it takes, from 0. Every widget moves up as far as it goes"`
	GridW *int `json:"grid_w,omitempty" minimum:"2" maximum:"12" doc:"How many columns it takes"`
	GridH *int `json:"grid_h,omitempty" minimum:"2" maximum:"12" doc:"How many rows it takes"`
}

func (p GridPlace) wish() domain.GridWish {
	return domain.GridWish{X: p.GridX, Y: p.GridY, W: p.GridW, H: p.GridH}
}

// WidgetBody is one box of the overview.
type WidgetBody struct {
	ID        uuid.UUID      `json:"id" format:"uuid"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Config    map[string]any `json:"config"`
	BoardID   string         `json:"board_id"`
	GridX     int            `json:"grid_x" minimum:"0" maximum:"10" doc:"The first of the twelve columns it takes, from 0"`
	GridY     int            `json:"grid_y" minimum:"0" doc:"The first row it takes, from 0"`
	GridW     int            `json:"grid_w" minimum:"2" maximum:"12" doc:"How many columns it takes"`
	GridH     int            `json:"grid_h" minimum:"2" maximum:"12" doc:"How many rows it takes"`
	Position  int            `json:"position" minimum:"0" doc:"Its place in the order, by row and then by column"`
	ColSpan   int            `json:"col_span" minimum:"1" maximum:"4" doc:"Its width in the four columns of older versions"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type widgetOutput struct{ Body WidgetBody }

// WidgetList is the widgets in their order.
type WidgetList struct {
	Widgets []WidgetBody `json:"widgets" nullable:"false"`
}

type widgetsOutput struct{ Body WidgetList }

// WidgetPlace is where a widget goes and how large it is there.
type WidgetPlace struct {
	ID uuid.UUID `json:"id" format:"uuid"`
	GridPlace
	Position *int `json:"position,omitempty" minimum:"0" doc:"Its place in the order, for callers that do not know the grid. Without it, that in the list"`
	ColSpan  *int `json:"col_span,omitempty" minimum:"1" maximum:"4" doc:"Its new width in the four columns of older versions"`
}

// WidgetOrder is the new layout of the widgets.
type WidgetOrder struct {
	Items []WidgetPlace `json:"items" nullable:"false" maxItems:"50" doc:"Those left out make room for the others, or follow in the order they had"`
}

func (h *handlers) registerWidgets() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-widgets",
		Method:      http.MethodGet,
		Path:        widgetsPath,
		Summary:     "What the overview shows",
		Description: "A new installation starts with a few widgets.",
		Tags:        widgetsTag,
	}), h.listWidgets)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-widget",
		Method:        http.MethodPost,
		Path:          widgetsPath,
		Summary:       "Add a widget",
		Tags:          widgetsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createWidget)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "reorder-widgets",
		Method:      http.MethodPost,
		Path:        widgetsPath + "/reorder",
		Summary:     "Move and resize the widgets",
		Description: "All of it or nothing. With a place on the grid for any widget, those named go there and " +
			"the others make room. Without one, all are laid out row by row in the order of the list.",
		Tags:          widgetsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.reorderWidgets)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-widget",
		Method:      http.MethodPut,
		Path:        widgetsPath + "/{id}",
		Summary:     "Change a widget",
		Tags:        widgetsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateWidget)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-widget",
		Method:        http.MethodDelete,
		Path:          widgetsPath + "/{id}",
		Summary:       "Remove a widget",
		Tags:          widgetsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteWidget)
}

// objectBody is a stored object as a response shows it.
func objectBody(raw json.RawMessage) map[string]any {
	object := map[string]any{}

	// What is stored was checked. An empty object is the honest answer to a damaged one.
	_ = json.Unmarshal(raw, &object)

	return object
}

func objectFrom(object map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(object)
	if err != nil {
		return nil, domain.Invalid("this cannot be stored")
	}

	return raw, nil
}

func widgetBody(widget domain.Widget) WidgetBody {
	return WidgetBody{
		ID:        widget.ID,
		Kind:      string(widget.Kind),
		Title:     widget.Title,
		Config:    objectBody(widget.Config),
		BoardID:   widget.BoardID,
		GridX:     widget.GridX,
		GridY:     widget.GridY,
		GridW:     widget.GridW,
		GridH:     widget.GridH,
		Position:  widget.Position,
		ColSpan:   widget.ColSpan,
		CreatedAt: widget.CreatedAt,
		UpdatedAt: widget.UpdatedAt,
	}
}

func (h *handlers) listWidgets(ctx context.Context, _ *struct{}) (*widgetsOutput, error) {
	widgets, err := h.Widgets.List(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &widgetsOutput{Body: WidgetList{Widgets: make([]WidgetBody, len(widgets))}}
	for i, widget := range widgets {
		out.Body.Widgets[i] = widgetBody(widget)
	}

	return out, nil
}

func (h *handlers) createWidget(ctx context.Context, in *struct{ Body WidgetRequest }) (*widgetOutput, error) {
	config, err := objectFrom(in.Body.Config)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	widget, err := h.Widgets.Create(ctx, domain.WidgetDraft{
		Widget: domain.Widget{
			Kind: domain.WidgetKind(in.Body.Kind), Title: in.Body.Title, Config: config, ColSpan: in.Body.ColSpan,
		},
		Grid: in.Body.wish(),
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &widgetOutput{Body: widgetBody(widget)}, nil
}

func (h *handlers) updateWidget(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body WidgetPatchRequest
},
) (*widgetOutput, error) {
	config, err := objectFrom(in.Body.Config)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	widget, err := h.Widgets.Update(ctx, domain.WidgetDraft{
		Widget: domain.Widget{ID: in.ID, Title: in.Body.Title, Config: config, ColSpan: in.Body.ColSpan},
		Grid:   in.Body.wish(),
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &widgetOutput{Body: widgetBody(widget)}, nil
}

func (h *handlers) deleteWidget(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Widgets.Delete(ctx, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) reorderWidgets(ctx context.Context, in *struct{ Body WidgetOrder }) (*struct{}, error) {
	places := make([]domain.WidgetPlace, len(in.Body.Items))
	for i, item := range in.Body.Items {
		places[i] = domain.WidgetPlace{ID: item.ID, Grid: item.wish(), Position: item.Position, ColSpan: item.ColSpan}
	}

	if err := h.Widgets.Reorder(ctx, places); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}
