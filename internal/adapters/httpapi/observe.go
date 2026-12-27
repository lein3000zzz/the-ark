package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/metrics/redkit"
	"github.com/lein3000zzz/the-watchers/pkg/observability/tracing/oteltracing"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/lein3000zzz/the-ark/internal/obs"
)

const (
	metricsSubsystem = "http"
	// unmatchedRoute stands for every path without a route, so that whoever probes for
	// paths does not make a metric series for each.
	unmatchedRoute = "unmatched"
)

type observer struct {
	log     logging.Logger
	kit     *redkit.Kit
	mux     *http.ServeMux
	next    http.Handler // the mux, or what stands before it
	tracing []otelhttp.Option
}

func newObserver(util *observability.Utility, mux *http.ServeMux, tracing ...otelhttp.Option) (*observer, error) {
	log := util.Logger.With("component", "http")

	kit, err := redkit.Register(redkit.Params{
		Manager:   util.MetricsManager,
		Logger:    log,
		Namespace: obs.Namespace,
		Subsystem: metricsSubsystem,
		Buckets:   redkit.MediumLongBuckets,
		Component: "HTTP",
	})
	if err != nil {
		return nil, fmt.Errorf("register HTTP metrics: %w", err)
	}

	return &observer{log: log, kit: kit, mux: mux, next: mux, tracing: tracing}, nil
}

// handler serves the mux with a span, metrics and a log record around each request. The
// client's classification must already be in the request's context.
func (o *observer) handler() http.Handler {
	opts := append([]otelhttp.Option{
		otelhttp.WithSpanNameFormatter(func(operation string, r *http.Request) string {
			if r.Pattern != "" {
				return r.Pattern
			}

			return operation
		}),
		otelhttp.WithPropagators(oteltracing.Propagator()),
		// A stranger's trace id is noted as a link, not continued: it could switch sampling off
		// or put the request into another trace.
		otelhttp.WithPublicEndpointFn(func(r *http.Request) bool {
			return !ClientInfoFrom(r.Context()).DirectTailnet
		}),
	}, o.tracing...)

	return otelhttp.NewHandler(http.HandlerFunc(o.serve), "http.request", opts...)
}

func (o *observer) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if path := logPath(r.URL.Path); path != r.URL.Path {
		// In place of what the span has already.
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("url.path", path))
	}

	_, route := o.mux.Handler(r)
	if route == "" {
		route = unmatchedRoute
	}

	recorder := &statusRecorder{ResponseWriter: w}
	start := time.Now()
	done := o.kit.Start(ctx, route)

	defer func() {
		cause := recover()
		if cause != nil {
			o.recovered(r, recorder, cause)
		}

		done(cause == nil && recorder.code() < http.StatusInternalServerError)
		o.record(r, route, recorder, time.Since(start))

		// With part of a response already out, only a broken connection tells the client.
		if cause != nil && recorder.started {
			panic(http.ErrAbortHandler)
		}
	}()

	o.next.ServeHTTP(recorder, r)
}

// recovered answers for a handler that panicked, unless it had begun to answer itself.
func (o *observer) recovered(r *http.Request, recorder *statusRecorder, cause any) {
	// The handler gave up on the connection on purpose; net/http closes it quietly.
	if err, ok := cause.(error); ok && errors.Is(err, http.ErrAbortHandler) {
		recorder.started = true

		return
	}

	o.log.Error(r.Context(), "request handler panicked",
		"panic", fmt.Sprint(cause),
		"stack", string(debug.Stack()),
	)

	if !recorder.started {
		http.Error(recorder, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		recorder.started = false
	}
}

// logPath is the path of a request without the token in it, if it has one. Whoever has that can
// see the embed, and logs are read by others than the pages that show it.
func logPath(path string) string {
	for _, prefix := range []string{publicPath + "/embeds/", publicPath + "/badges/", badgePath + "/"} {
		// Anywhere in it, as the path may be one that leads nowhere.
		if before, _, found := strings.Cut(path, prefix); found {
			return before + prefix + "…"
		}
	}

	return path
}

// record logs the path but not the query, which may carry tokens.
func (o *observer) record(r *http.Request, route string, recorder *statusRecorder, took time.Duration) {
	client := ClientInfoFrom(r.Context())

	level := logging.LevelInfo
	switch {
	case recorder.code() >= http.StatusInternalServerError:
		level = logging.LevelWarn
	case route == healthRoute:
		level = logging.LevelDebug
	}

	o.log.Log(r.Context(), level, "request",
		"method", r.Method,
		"route", route,
		"path", logPath(r.URL.Path),
		"status", recorder.code(),
		"bytes", recorder.bytes,
		"duration_ms", float64(took.Microseconds())/1000,
		"client_ip", client.RealIP.String(),
		"remote_ip", client.RemoteIP.String(),
		"via_cloudflare", client.ViaCloudflare,
		"direct_tailnet", client.DirectTailnet,
	)
}

// statusRecorder remembers what was answered. Unwrap keeps flushing and deadlines working
// through http.ResponseController.
type statusRecorder struct {
	http.ResponseWriter

	status  int
	bytes   int64
	started bool
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) WriteHeader(status int) {
	// Informational answers come before the real one.
	if !s.started && status >= http.StatusOK {
		s.status = status
		s.started = true
	}

	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if !s.started {
		s.status = http.StatusOK
		s.started = true
	}

	n, err := s.ResponseWriter.Write(p)
	s.bytes += int64(n)

	return n, err
}

// code is the status, which is 200 for a handler that never set one.
func (s *statusRecorder) code() int {
	if s.status == 0 {
		return http.StatusOK
	}

	return s.status
}
