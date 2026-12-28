package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"go.opentelemetry.io/otel/trace"

	"github.com/lein3000zzz/the-ark/internal/adapters/github"
	"github.com/lein3000zzz/the-ark/internal/adapters/httpapi"
	"github.com/lein3000zzz/the-ark/internal/adapters/pluginhost"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/email"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/telegram"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/webhook"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/cliproxy"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/grafana"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/tailscale"
	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/adapters/updaterclient"
	"github.com/lein3000zzz/the-ark/internal/buildinfo"
	"github.com/lein3000zzz/the-ark/internal/config"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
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
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/obs"
)

const (
	tracerName = "github.com/lein3000zzz/the-ark/cmd/ark"

	readHeaderTimeout = 10 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 2 * time.Minute

	// Together under the 10 seconds Docker waits before it kills a container, with another second for the
	// plugins to end.
	drainTimeout = 5 * time.Second
	flushTimeout = 3 * time.Second
)

func serve(ctx context.Context) (err error) {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	stack, err := obs.Setup(ctx, cfg)
	if err != nil {
		return err
	}

	defer func() {
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		defer cancel()

		err = errors.Join(err, stack.Shutdown(flushCtx))
	}()

	build := buildinfo.Get()
	stack.Logger.Info(ctx, "starting", "version", build.Version, "commit", build.Commit, "go", build.GoVersion)

	db, err := openDatabase(ctx, cfg, stack)
	if err != nil {
		return err
	}
	defer db.Close()

	app, err := newApplication(ctx, cfg, build, database{store: db.Store(), pinger: db}, stack)
	if err != nil {
		return err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}

	stack.Logger.Info(ctx, "listening", "addr", listener.Addr().String(), "admin_addr", cfg.AdminAddr)

	stopPolling := app.poll(ctx)
	defer stopPolling()

	return serveHTTP(ctx, listener, app, stack)
}

// application is what runs: the API, what it streams, and what polls in the background.
type application struct {
	api        http.Handler
	streams    *httpapi.EventStreams
	scheduler  *telemetry.Scheduler
	connectors *telemetry.Connectors
	updates    *updates.Service
	alerts     *alerts.Service
	// plugins may get more of them while everything runs, which external does.
	plugins  *ports.PluginRegistry
	external *plugins.Service
}

// database is where the services keep everything.
type database struct {
	store  ports.Store
	pinger ports.DBPinger
}

// poll starts the scheduler, the looking for updates, what sends alerts, and the external plugins. The
// function it returns stops them and every other poll in the background, and waits for those in progress,
// as they still need the database.
func (a *application) poll(ctx context.Context) func() {
	var group sync.WaitGroup

	ctx, cancel := context.WithCancel(ctx)

	group.Go(func() { a.scheduler.Run(ctx) })
	group.Go(func() { a.updates.Run(ctx) })
	group.Go(func() { a.alerts.Run(ctx) })
	group.Go(func() { a.external.Run(ctx) })

	return func() {
		cancel()
		a.connectors.Close()
		a.alerts.Close()
		group.Wait()
		// Last, as what was still being read may have been read through them.
		a.external.Close()
	}
}

// newPlugins returns the plugins that come with this version.
func newPlugins(cfg config.Config, store ports.UserStore, mailer ports.Mailer, log logging.Logger) (*ports.PluginRegistry, error) {
	return ports.NewPluginRegistry(
		proxmox.New(cfg.ConnectorProxy),
		tailscale.New(cfg.ConnectorProxy),
		grafana.New(cfg.ConnectorProxy),
		cliproxy.New(cfg.ConnectorProxy),
		telegram.New(telegram.Options{PublicURL: cfg.PublicURL, Log: log}),
		email.New(mailer, store),
		webhook.New(cfg.ConnectorProxy),
	)
}

// newApplication puts everything together: the services on the database, and the API on them.
func newApplication(
	ctx context.Context, cfg config.Config, build buildinfo.Info, db database, stack *obs.Stack,
) (*application, error) {
	store := db.store

	secrets, err := vault.New(cfg.SecretKey.Reveal())
	if err != nil {
		return nil, err
	}

	mailSettings, sender := newMail(store, secrets, stack.Logger)

	registry, err := newPlugins(cfg, store, sender, stack.Logger)
	if err != nil {
		return nil, err
	}

	host, err := pluginhost.New(ctx, pluginhost.Options{
		Dir: cfg.PluginsDir, TrustedKeys: cfg.PluginTrustedKeys, MemoryMB: cfg.PluginMemoryMB, Proxy: cfg.ConnectorProxy, Log: stack.Logger,
	})
	if err != nil {
		return nil, err
	}

	hub, streams := events.New(), httpapi.NewEventStreams()
	external := plugins.New(plugins.Options{
		Store: store, Host: host, Registry: registry, Events: hub, Log: stack.Logger, Version: build.Version,
	})
	alertService := alerts.New(alerts.Options{
		Store: store, Vault: secrets, Registry: registry, Events: hub, DB: db.pinger, Log: stack.Logger, PublicURL: cfg.PublicURL,
		GroupWindow: cfg.AlertGroupWindow,
	})

	authService, err := newAuth(cfg, store, sender, alertService, stack.Logger)
	if err != nil {
		return nil, err
	}

	if err := bootstrap(ctx, cfg, authService, stack.Logger); err != nil {
		return nil, err
	}

	installation := domain.Installation{
		Name:      buildinfo.Name,
		Version:   build.Version,
		Commit:    build.Commit,
		BuildDate: build.BuildDate,
		PublicURL: cfg.PublicURL,
	}

	bookmarkService := bookmarks.New(bookmarks.Options{Store: store, Events: hub, Watcher: alertService})
	widgetService := widgets.New(store, registry, hub)
	connectors := telemetry.NewConnectors(telemetry.Options{
		Store: store, Vault: secrets, Registry: registry, Events: hub, Watcher: alertService, Ark: alertService, Log: stack.Logger,
	})

	health := system.New(db.pinger, store, sender, installation, stack.Logger)
	embedService := embeds.New(embeds.Options{
		Store: store, Events: hub, Health: health, Registry: registry, Log: stack.Logger,
	})

	updateService := updates.New(updates.Options{
		Store: store,
		Releases: github.New(github.Options{
			APIURL: cfg.GitHubAPIURL, Repo: cfg.GitHubRepo, Token: cfg.GitHubToken.Reveal(),
		}),
		Updater:      updaterclient.New(cfg.UpdaterURL, cfg.UpdaterToken.Reveal()),
		Mailer:       sender,
		Events:       hub,
		Ark:          alertService,
		Log:          stack.Logger,
		Installation: installation,
		Interval:     cfg.UpdateCheckInterval,
	})

	scheduler, err := telemetry.NewScheduler(telemetry.SchedulerOptions{
		Sources:   []telemetry.Source{bookmarkService, connectors},
		Store:     store,
		Events:    hub,
		Metrics:   stack.Metrics,
		Namespace: obs.Namespace,
		Log:       stack.Logger,
	})
	if err != nil {
		return nil, err
	}

	alertService.Attach(map[domain.SourceKind]alerts.Prober{
		domain.SourceBookmark: bookmarkService, domain.SourceConnector: connectors,
	}, scheduler.Beating)

	api, err := httpapi.NewRouter(httpapi.Options{
		System: health,
		Auth:   authService,
		Mail:   mail.New(store, mailSettings, sender, cfg.PublicURL),
		Backup: backup.New(backup.Options{
			Store: store, Mail: mailSettings, Bookmarks: bookmarkService, Widgets: widgetService,
			Connectors: connectors, Embeds: embedService, Alerts: alertService, Installation: installation,
		}),
		Bookmarks:      bookmarkService,
		Widgets:        widgetService,
		Embeds:         embedService,
		Connectors:     connectors,
		Search:         search.New(store, registry),
		Updates:        updateService,
		Alerts:         alertService,
		Plugins:        external,
		Events:         hub,
		Streams:        streams,
		PublicURL:      cfg.PublicURL,
		Observability:  stack.Utility,
		TrustedProxies: cfg.TrustedProxies,
		TunnelProxies:  cfg.TunnelProxies,
	})
	if err != nil {
		return nil, err
	}

	return &application{
		api: api, streams: streams, scheduler: scheduler, connectors: connectors, updates: updateService,
		alerts: alertService, plugins: registry, external: external,
	}, nil
}

// bootstrap creates the first account from the settings, if they name one.
func bootstrap(ctx context.Context, cfg config.Config, service *auth.Service, log logging.Logger) error {
	if cfg.AdminEmail == "" {
		return nil
	}

	created, err := service.Bootstrap(ctx, cfg.AdminEmail, cfg.AdminPassword.Reveal())
	if err != nil {
		return fmt.Errorf("create the first account from ARK_ADMIN_EMAIL and ARK_ADMIN_PASSWORD: %w", err)
	}

	if created {
		log.Warn(ctx, "created the first account from ARK_ADMIN_EMAIL; signing in needs a code, and until a mail "+
			"server is set up only recovery codes give one: run \"ark auth reset-2fa --email <email>\" to get them")
	}

	return nil
}

func openDatabase(ctx context.Context, cfg config.Config, stack *obs.Stack) (*postgres.DB, error) {
	db, err := postgres.Connect(ctx, cfg.DatabaseURL.Reveal())
	if err != nil {
		return nil, err
	}

	err = stack.Tracer.WithSpan(ctx, tracerName, "migrate", func(ctx context.Context, _ trace.Span) error {
		applied, err := db.Migrate(ctx)
		if err != nil {
			return err
		}

		stack.Logger.Info(ctx, "database schema is up to date", "applied", len(applied))

		return nil
	})
	if err != nil {
		db.Close()

		return nil, err
	}

	return db, nil
}

// serveHTTP serves until ctx ends, then lets requests in progress finish.
func serveHTTP(ctx context.Context, listener net.Listener, app *application, stack *obs.Stack) error {
	server := &http.Server{
		Handler:           app.api,
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	// A stream never ends by itself, and a shutdown would wait for it.
	server.RegisterOnShutdown(app.streams.Close)
	// Nor does it have to wait for a plugin that takes its time to start.
	server.RegisterOnShutdown(app.external.Closing)

	failed := make(chan error, 1)

	go func() { failed <- server.Serve(listener) }()

	var cause error

	select {
	case err := <-failed:
		return fmt.Errorf("serve HTTP: %w", err)
	case cause = <-stack.AdminErrors:
	case <-ctx.Done():
		stack.Logger.Info(ctx, "shutting down")
	}

	drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()

	if err := server.Shutdown(drainCtx); err != nil {
		stack.Logger.Warn(ctx, "some requests did not finish in time", logging.Err(err))
		cause = errors.Join(cause, server.Close())
	}

	return cause
}
