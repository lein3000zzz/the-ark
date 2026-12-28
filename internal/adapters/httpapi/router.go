// Package httpapi is the HTTP adapter: the routes, their documentation and what surrounds
// every request.
package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/buildinfo"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/core/services/backup"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/core/services/plugins"
	"github.com/lein3000zzz/the-ark/internal/core/services/search"
	"github.com/lein3000zzz/the-ark/internal/core/services/system"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/core/services/updates"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
)

const (
	basePath = "/api/v1"
	// contractVersion is the API's own. The application's version would change the
	// committed document with every build.
	contractVersion = "1.0.0"
	openAPIPath     = "/api/openapi"
)

// Options is what the router needs.
type Options struct {
	System     *system.Service
	Auth       *auth.Service
	Mail       *mail.Service
	Backup     *backup.Service
	Bookmarks  *bookmarks.Service
	Widgets    *widgets.Service
	Embeds     *embeds.Service
	Connectors *telemetry.Connectors
	Search     *search.Service
	Updates    *updates.Service
	Alerts     *alerts.Service
	// Plugins has the external ones. Those that run are with the Connectors.
	Plugins *plugins.Service

	// Events is what the live stream passes on, and Streams what ends it at a shutdown.
	Events  *events.Hub
	Streams *EventStreams

	// PublicURL is the origin people open. Requests from it are not another site's.
	PublicURL string

	Observability  *observability.Utility
	TrustedProxies []netip.Prefix
	TunnelProxies  []netip.Prefix
}

// handlers are the operations, with what they need.
type handlers struct {
	Options

	api huma.API
	log logging.Logger
	// strangers limits what anyone can ask for without a session.
	strangers *strangerLimits
}

// NewRouter returns the whole API as one handler.
func NewRouter(opts Options) (http.Handler, error) {
	mux := http.NewServeMux()
	registerRoutes(mux, opts, opts.Observability.Logger.With("component", "http"))

	observer, err := newObserver(opts.Observability, mux)
	if err != nil {
		return nil, err
	}

	observer.next, err = refuseOtherSites(opts.PublicURL, mux)
	if err != nil {
		return nil, fmt.Errorf("trust the public URL: %w", err)
	}

	classifier := clientClassifier{trusted: opts.TrustedProxies, tunnels: opts.TunnelProxies}

	return classifier.middleware(observer.handler()), nil
}

// Spec returns the OpenAPI document of the API, formatted, the same bytes every time. No
// handler runs, so it needs none of the services.
func Spec() ([]byte, error) {
	api := registerRoutes(http.NewServeMux(), Options{}, logging.Noop())

	raw, err := json.Marshal(api.OpenAPI())
	if err != nil {
		return nil, fmt.Errorf("encode OpenAPI document: %w", err)
	}

	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, fmt.Errorf("format OpenAPI document: %w", err)
	}

	out.WriteByte('\n')

	return out.Bytes(), nil
}

func registerRoutes(mux *http.ServeMux, opts Options, log logging.Logger) huma.API {
	cfg := huma.DefaultConfig(buildinfo.Name+" API", contractVersion)
	cfg.Info.Description = "Self-hosted homelab dashboard and embeddable telemetry hub."
	cfg.OpenAPIPath = openAPIPath
	// The documentation page would load its scripts from a third party.
	cfg.DocsPath = ""
	// Without schema links, responses hold only what the document says.
	cfg.SchemasPath = ""
	cfg.CreateHooks = nil
	cfg.Transformers = append(cfg.Transformers, hideValues)
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		sessionScheme: {Type: "apiKey", In: "cookie", Name: sessionCookie},
	}

	api := humago.New(mux, cfg)
	api.UseMiddleware(identify)

	h := &handlers{Options: opts, api: api, log: log, strangers: newStrangerLimits()}
	h.registerSystem()
	h.registerAuth()
	h.registerAccount()
	h.registerSettings()
	h.registerBookmarks()
	h.registerWidgets()
	h.registerEmbeds()
	h.registerPublicEmbeds()
	h.registerConnectors()
	h.registerPlugins()
	h.registerExternalPlugins()
	h.registerPower()
	h.registerCLIProxy()
	h.registerLive()
	h.registerUpdates()
	h.registerAlerts()

	return api
}
