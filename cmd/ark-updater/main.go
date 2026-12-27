// Command ark-updater replaces The Ark's containers with those of another version. It runs
// beside them, with the Docker socket, and does so when the API asks.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging/slogging"

	"github.com/lein3000zzz/the-ark/internal/buildinfo"
	"github.com/lein3000zzz/the-ark/internal/updater"
)

const usage = `Usage: ark-updater [command]

Commands:
  serve     wait for the API to ask for an update (default)
  apply     do an update; serve runs this in a container of its own
  version   print the version

Settings of serve, from the environment:
  ARK_UPDATER_TOKEN       the token that the API sends, at least 32 characters (required)
  ARK_UPDATER_ADDR        where to listen (:8080)
  ARK_UPDATER_SERVICES    the services to update, the API first (api,web,proxy)
  ARK_UPDATER_HEALTH_URL  what answers 200 once the API works (http://api:8080/api/v1/health)
  ARK_UPDATER_STATE_DIR   where a volume keeps how the update goes (/var/lib/ark-updater)
`

const (
	// binary is where the image has this program.
	binary = "/usr/local/bin/ark-updater"

	defaultAddr      = ":8080"
	defaultServices  = "api,web,proxy"
	defaultHealthURL = "http://api:8080/api/v1/health"
	defaultStateDir  = "/var/lib/ark-updater"

	requestTimeout = 10 * time.Second
	// answerTimeout is longer than it takes to start an update.
	answerTimeout   = 30 * time.Second
	shutdownTimeout = 5 * time.Second
)

var errUsage = errors.New("bad usage")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)

	stop()

	switch {
	case err == nil:
	case errors.Is(err, errUsage), errors.Is(err, flag.ErrHelp):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "ark-updater:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}

	switch command {
	case "serve":
		if len(args) > 0 {
			_, _ = fmt.Fprintf(stderr, "ark-updater serve: unexpected argument %q\n", args[0])

			return errUsage
		}

		return serve(ctx, getenv)
	case "apply":
		update, err := updater.ParseApply(args, stderr)
		if err != nil {
			return err
		}

		return update.Do(ctx, stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, buildinfo.Get())

		return err
	case "help", "-h", "--help":
		_, err := fmt.Fprint(stdout, usage)

		return err
	default:
		_, _ = fmt.Fprintf(stderr, "ark-updater: unknown command %q\n\n%s", command, usage)

		return errUsage
	}
}

func serve(ctx context.Context, getenv func(string) string) error {
	get := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}

		return fallback
	}

	log, err := slogging.NewSlogLoggerWithConfig(slogging.Config{
		Level: logging.LevelInfo, Format: logging.FormatJSON, ToStdout: true,
	})
	if err != nil {
		return fmt.Errorf("set up logging: %w", err)
	}
	defer func() { _ = log.Close() }()

	self, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("find the updater's own container: %w", err)
	}

	stateDir := get("ARK_UPDATER_STATE_DIR", defaultStateDir)
	services := splitList(get("ARK_UPDATER_SERVICES", defaultServices))

	server, err := updater.NewServer(updater.ServerOptions{
		Token: get("ARK_UPDATER_TOKEN", ""),
		Launcher: updater.Docker{
			Runner: updater.CLI{}, Self: self, Services: services, StateDir: stateDir, Binary: binary,
			HealthURL: get("ARK_UPDATER_HEALTH_URL", defaultHealthURL),
		},
		State: updater.NewState(stateDir),
		Log:   log,
	})
	if err != nil {
		return fmt.Errorf("ARK_UPDATER_TOKEN: %w", err)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", get("ARK_UPDATER_ADDR", defaultAddr))
	if err != nil {
		return fmt.Errorf("ARK_UPDATER_ADDR: %w", err)
	}

	log.Info(ctx, "listening",
		"addr", listener.Addr().String(), "version", buildinfo.Get().Version, "services", strings.Join(services, ","))

	return listen(ctx, listener, server.Handler())
}

// listen serves until ctx ends, then lets requests in progress finish.
func listen(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: requestTimeout, ReadTimeout: requestTimeout, WriteTimeout: answerTimeout,
	}
	failed := make(chan error, 1)

	go func() { failed <- server.Serve(listener) }()

	select {
	case err := <-failed:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}

	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	return server.Shutdown(drain)
}

func splitList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })
}
