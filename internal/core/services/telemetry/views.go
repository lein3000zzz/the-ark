package telemetry

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// Plugins returns what every plugin says about itself.
func (s *Connectors) Plugins() []domain.PluginManifest { return s.registry.Manifests() }

// Plugin returns what one plugin says about itself.
func (s *Connectors) Plugin(id string) (domain.PluginManifest, error) {
	manifest, ok := s.registry.Manifest(id)
	if !ok {
		return domain.PluginManifest{}, domain.ErrNotFound
	}

	return manifest, nil
}

// Signals returns what someone may want to be told of, as of the last poll. A connector whose plugin
// has none, or that did not answer, has none.
func (s *Connectors) Signals(ctx context.Context, id uuid.UUID) ([]domain.Signal, error) {
	connector, snapshot, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if snapshot == nil {
		return []domain.Signal{}, nil
	}

	return ExtractSignals(s.registry, connector, *snapshot)
}

// ExtractSignals has the plugin of a connector find the signals in a snapshot of it. There are none in
// one of a system that did not answer.
func ExtractSignals(
	registry *ports.PluginRegistry, connector domain.Connector, snapshot domain.Snapshot,
) ([]domain.Signal, error) {
	extractor, ok := ports.Capable[ports.SignalExtractor](registry, string(connector.Kind), domain.CapabilitySignals)
	if !ok || snapshot.Status == domain.StatusError {
		return []domain.Signal{}, nil
	}

	connector.SealedSecret = ""

	var signals []domain.Signal

	if err := ports.Guarded(string(connector.Kind), func() {
		signals = extractor.ExtractSignals(snapshot.Payload, connector)
	}); err != nil {
		return nil, fmt.Errorf("extract signals: %w", err)
	}

	return append([]domain.Signal{}, slices.DeleteFunc(signals, func(signal domain.Signal) bool { return !signal.Valid() })...), nil
}

// View describes the page of a connector or, with the ID of one, a widget about it.
func (s *Connectors) View(ctx context.Context, id, widgetID uuid.UUID) (domain.PluginPageView, error) {
	connector, snapshot, err := s.Get(ctx, id)
	if err != nil {
		return domain.PluginPageView{}, err
	}

	view := domain.PluginPageView{Plugin: string(connector.Kind), Blocks: []domain.UIBlock{}}

	var widget *domain.Widget

	if widgetID != uuid.Nil {
		if widget, err = s.widgetOf(ctx, widgetID, view.Plugin); err != nil {
			return domain.PluginPageView{}, err
		}
	}

	provider, ok := ports.Capable[ports.UIProvider](s.registry, view.Plugin, domain.CapabilityUIBlocks)
	if view.Supported = ok; !ok || snapshot == nil {
		return view, nil
	}

	view.UpdatedAt = &snapshot.RecordedAt

	// There is nothing in it to show.
	if snapshot.Status == domain.StatusError {
		return view, nil
	}

	connector.SealedSecret = ""

	if err := ports.Guarded(view.Plugin, func() {
		if widget != nil {
			view.Blocks = provider.RenderWidget(widget.Kind, snapshot.Payload, connector, widget.Config)
		} else {
			view.Blocks = provider.RenderPage(snapshot.Payload, connector)
		}
	}); err != nil {
		s.log.Error(ctx, "cannot show a connector", "connector_id", id.String(), logging.Err(err))

		view.Blocks = []domain.UIBlock{{
			Type: domain.BlockNotice, Notice: &domain.UINotice{Tone: domain.StatusError, Text: "The plugin could not show this."},
		}}
	}

	view.Blocks = domain.CleanBlocks(view.Blocks)

	return view, nil
}

// widgetOf finds a widget that a plugin brings.
func (s *Connectors) widgetOf(ctx context.Context, id uuid.UUID, plugin string) (*domain.Widget, error) {
	widgets, err := s.store.Widgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list widgets: %w", err)
	}

	at := slices.IndexFunc(widgets, func(widget domain.Widget) bool { return widget.ID == id })
	if at < 0 {
		return nil, domain.ErrNotFound
	}

	if owner, _ := s.registry.OwnerOfWidget(widgets[at].Kind); owner != plugin {
		return nil, domain.Invalid("this widget is not about a connector of this kind")
	}

	return &widgets[at], nil
}
