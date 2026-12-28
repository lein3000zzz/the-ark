// Package obs wires logs, metrics, traces and profiles for the process.
package obs

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/admin"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging/slogging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics/prommetrics"
	"github.com/lein3000zzz/the-watchers/pkg/observability/profiling"
	"github.com/lein3000zzz/the-watchers/pkg/observability/profiling/pyroscopeprof"
	"github.com/lein3000zzz/the-watchers/pkg/observability/tracing"
	"github.com/lein3000zzz/the-watchers/pkg/observability/tracing/oteltracing"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/lein3000zzz/the-ark/internal/buildinfo"
	"github.com/lein3000zzz/the-ark/internal/config"
)

const (
	// Namespace starts the name of every metric.
	Namespace   = "ark"
	serviceName = "the-ark-api"

	otlpTracesPath = "/v1/traces"

	blockRate     = 10_000
	mutexFraction = 100

	// profilerTimeout leaves the rest of the shutdown's time to traces and logs.
	profilerTimeout = time.Second
)

// Stack is the process's observability.
type Stack struct {
	Utility *observability.Utility
	Logger  logging.Logger
	Metrics metrics.Manager
	Tracer  tracing.TracerManager

	// AdminErrors gets the reason if the admin listener stops by itself.
	AdminErrors <-chan error

	// Shutdown flushes and stops everything, the logger last.
	Shutdown func(ctx context.Context) error
}

// Setup starts everything cfg asks for, the internal admin listener included. When it
// fails, what had already started is stopped again.
func Setup(ctx context.Context, cfg config.Config) (_ *Stack, err error) {
	logger, err := slogging.NewSlogLoggerWithConfig(slogging.Config{
		Level:    cfg.LogLevel,
		Format:   cfg.LogFormat,
		ToStdout: true,
	}, oteltracing.CorrelateCore)
	if err != nil {
		return nil, fmt.Errorf("set up logging: %w", err)
	}

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	util := observability.NewUtility(
		logger,
		prommetrics.NewManager(registry, registry),
		oteltracing.DefaultOtelManager(),
		func(context.Context) error { return logger.Close() },
	)

	defer func() {
		if err != nil {
			err = errors.Join(err, util.Shutdown(context.WithoutCancel(ctx)))
		}
	}()

	provider, err := newTracerProvider(ctx, cfg.OTelEndpoint)
	if err != nil {
		return nil, fmt.Errorf("set up tracing: %w", err)
	}

	util.OnShutdown(provider.Shutdown)
	otel.SetTracerProvider(provider)

	background := context.WithoutCancel(ctx)

	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn(background, "tracing failed", logging.Err(err))
	}))
	oteltracing.InstallPropagator()

	routes := []admin.Route{{Path: "/metrics", Handler: util.MetricsManager.Handler()}}

	// Go runs one CPU profile at a time, so profiles are either pushed or scraped.
	if cfg.PyroscopeURL != "" {
		profiler, err := pyroscopeprof.Start(profilingConfig(profiling.ModePush, cfg.PyroscopeURL), logger)
		if err != nil {
			return nil, fmt.Errorf("set up profiling: %w", err)
		}

		util.OnShutdown(bounded(profiler.Shutdown, profilerTimeout))
	} else {
		profiling.Apply(profilingConfig(profiling.ModePull, ""))
		routes = append(routes, admin.Route{Path: "/debug/pprof/", Handler: profiling.Handler()})
	}

	adminErrors, err := serveAdmin(ctx, cfg.AdminAddr, util, routes)
	if err != nil {
		return nil, err
	}

	return &Stack{
		Utility:     util,
		Logger:      util.Logger,
		Metrics:     util.MetricsManager,
		Tracer:      util.TracerManager,
		AdminErrors: adminErrors,
		Shutdown:    util.Shutdown,
	}, nil
}

// bounded gives up on a stop that takes longer than limit. The profiler waits for an upload
// in progress, for up to 30 seconds, whatever its context says.
func bounded(stop observability.ShutdownFunc, limit time.Duration) observability.ShutdownFunc {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()

		stopped := make(chan error, 1)

		go func() { stopped <- stop(ctx) }()

		select {
		case err := <-stopped:
			return err
		case <-ctx.Done():
			return fmt.Errorf("stop profiling: %w", ctx.Err())
		}
	}
}

// serveAdmin listens before it returns, so a taken port stops the start.
func serveAdmin(
	ctx context.Context, addr string, util *observability.Utility, routes []admin.Route,
) (<-chan error, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen for admin on %s: %w", addr, err)
	}

	server := admin.New(admin.Config{Addr: addr}, routes...)
	util.OnShutdown(server.Shutdown)

	failed := make(chan error, 1)

	go func() {
		if err := server.Serve(listener); err != nil {
			failed <- fmt.Errorf("serve admin: %w", err)
		}
	}()

	return failed, nil
}

// newTracerProvider makes spans even with nowhere to send them, so that logs still carry
// the ids that tie one request's records together.
func newTracerProvider(ctx context.Context, endpoint string) (*sdktrace.TracerProvider, error) {
	build := buildinfo.Get()

	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", serviceName),
		attribute.String("service.version", build.Version),
	))
	if err != nil {
		return nil, fmt.Errorf("describe the service: %w", err)
	}

	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}

	if endpoint != "" {
		target, err := tracesURL(endpoint)
		if err != nil {
			return nil, err
		}

		exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(target))
		if err != nil {
			return nil, fmt.Errorf("create the OTLP exporter: %w", err)
		}

		opts = append(opts, sdktrace.WithBatcher(exporter))
	}

	return sdktrace.NewTracerProvider(opts...), nil
}

// tracesURL adds the standard path to a collector's base address, as the exporter would
// otherwise post to its root. An address with a path of its own is kept.
func tracesURL(endpoint string) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("parse the OTLP endpoint: %w", err)
	}

	if strings.Trim(parsed.Path, "/") == "" {
		parsed.Path = otlpTracesPath
	}

	return parsed.String(), nil
}

func profilingConfig(mode profiling.Mode, server string) profiling.Config {
	return profiling.Config{
		Mode: mode,
		Profiles: []profiling.Profile{
			profiling.ProfileCPU,
			profiling.ProfileHeap,
			profiling.ProfileGoroutine,
			profiling.ProfileBlock,
			profiling.ProfileMutex,
		},
		BlockRate:       blockRate,
		MutexFraction:   mutexFraction,
		ApplicationName: serviceName,
		ServerAddress:   server,
		Tags:            map[string]string{"version": buildinfo.Get().Version},
	}
}
