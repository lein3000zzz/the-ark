package widgets_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/plugintest"
)

func kinds(list []domain.Widget) []domain.WidgetKind {
	all := make([]domain.WidgetKind, len(list))
	for i, widget := range list {
		all[i] = widget.Kind
	}

	return all
}

func TestFirstWidgets(t *testing.T) {
	t.Parallel()

	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			list, err := service.List(t.Context())
			if assert.NoError(t, err) {
				assert.Equal(t, []domain.WidgetKind{domain.WidgetSystemHealth, domain.WidgetBookmarks}, kinds(list))
			}
		})
	}

	group.Wait()

	list, err := service.List(t.Context())
	require.NoError(t, err)

	for _, widget := range list {
		require.NoError(t, service.Delete(t.Context(), widget.ID))
	}

	list, err = service.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, list, "whoever removes all of them wants none")
}

func TestLayout(t *testing.T) {
	t.Parallel()

	hub := events.New()
	service := widgets.New(memstore.New(), plugintest.Registry(t), hub)

	list, err := service.List(t.Context())
	require.NoError(t, err)

	added, err := service.Create(t.Context(), domain.Widget{Kind: domain.WidgetConnectorSummary, Title: "Connectors"})
	require.NoError(t, err)
	assert.Equal(t, 1, added.ColSpan)

	queue := hub.Subscribe(t.Context())
	wide, tooWide := 4, 5

	require.NoError(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: added.ID, ColSpan: &wide}, {ID: list[1].ID}}))
	assert.Equal(t, domain.EventWidgetChanged, (<-queue).Kind)

	list, err = service.List(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.WidgetKind{
		domain.WidgetConnectorSummary, domain.WidgetBookmarks, domain.WidgetSystemHealth,
	}, kinds(list))
	assert.Equal(t, 4, list[0].ColSpan)
	assert.Equal(t, 3, list[1].ColSpan, "it keeps the width it had")

	require.Error(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: list[2].ID}, {ID: added.ID, ColSpan: &tooWide}}))
	require.ErrorIs(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: list[2].ID}, {ID: uuid.New()}}), domain.ErrNotFound)

	after, err := service.List(t.Context())
	require.NoError(t, err)
	assert.Equal(t, list, after, "all of it or nothing")
}

func TestUpdate(t *testing.T) {
	t.Parallel()

	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	list, err := service.List(t.Context())
	require.NoError(t, err)

	widget, err := service.Update(t.Context(), domain.Widget{
		ID: list[1].ID, Title: "Media", ColSpan: 2, Config: json.RawMessage(`{"group": "Media"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, domain.WidgetBookmarks, widget.Kind)
	assert.JSONEq(t, `{"group":"Media"}`, string(widget.Config))

	_, err = service.Update(t.Context(), domain.Widget{ID: uuid.New(), Title: "x", ColSpan: 1})
	require.ErrorIs(t, err, domain.ErrNotFound)
	require.ErrorIs(t, service.Delete(t.Context(), uuid.New()), domain.ErrNotFound)

	for name, bad := range map[string]domain.Widget{
		"unknown kind": {Kind: "clock", Title: "x"},
		"no title":     {Kind: domain.WidgetBookmarks},
		"too wide":     {Kind: domain.WidgetBookmarks, Title: "x", ColSpan: 5},
		"no object":    {Kind: domain.WidgetBookmarks, Title: "x", Config: json.RawMessage(`[1]`)},
	} {
		var invalid *domain.InvalidError

		_, err := service.Create(t.Context(), bad)
		require.ErrorAs(t, err, &invalid, name)
	}
}
