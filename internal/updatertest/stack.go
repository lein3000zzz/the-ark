// Package updatertest stands in for the docker command and a Compose project, for tests of the
// updater and of what asks it.
package updatertest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lein3000zzz/the-ark/internal/updater"
)

const (
	// Self is the updater's container.
	Self    = "self"
	project = "the-ark"
	version = "ARK_VERSION"

	// Volume is the updater's.
	Volume = "the-ark_updater-state"

	socket = "/run/docker.sock"
)

type object = map[string]any

var _ updater.Runner = (*Stack)(nil)

// Stack is a Compose project of which a test says what goes wrong. It has the env file and the
// updater's volume on the disk, everything else in memory.
type Stack struct {
	Dir      string
	EnvFile  string
	StateDir string
	// Health answers for the API.
	Health *httptest.Server

	mu       sync.Mutex
	images   map[string]string // the version that each service runs
	starts   int
	commands []string
	broken   map[string]string // versions whose API does not work, and what is wrong
	missing  map[string]bool   // versions without images
	refuse   string            // docker compose up fails for this version
	updates  sync.WaitGroup
	updating string // the state of the container that does an update
	hold     chan struct{}
	onStart  func(version string)
	// warning is what docker compose says each time.
	warning string
}

// New returns a Stack that runs a version, which its env file names.
func New(t testing.TB, current string) *Stack {
	t.Helper()

	dir := t.TempDir()
	s := &Stack{
		Dir: dir, EnvFile: filepath.Join(dir, ".env"), StateDir: t.TempDir(),
		images:  map[string]string{"api": current, "web": current, "proxy": current, "updater": current},
		broken:  map[string]string{},
		missing: map[string]bool{},
	}

	if err := os.WriteFile(s.EnvFile, []byte("ARK_SECRET_KEY=x\n"+version+"="+current+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s.Health = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.broken[s.images["api"]] == "health" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(s.Health.Close)
	t.Cleanup(s.updates.Wait)

	return s
}

// Break makes a version fail once it runs: with "health", its API reports so, and with
// "restart", its containers start again and again.
func (s *Stack) Break(version, how string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.broken[version] = how
}

// Unpublish makes a version one without images.
func (s *Stack) Unpublish(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.missing[version] = true
}

// RefuseToStart makes docker compose up fail for a version.
func (s *Stack) RefuseToStart(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.refuse = version
}

// Hold keeps updates from beginning until the function it returns is called.
func (s *Stack) Hold() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	hold := make(chan struct{})
	s.hold = hold

	return sync.OnceFunc(func() { close(hold) })
}

// Warn makes docker compose say something with every command.
func (s *Stack) Warn(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.warning = text
}

// OnStart calls fn with the version whenever the API's container is replaced.
func (s *Stack) OnStart(fn func(version string)) { s.onStart = fn }

// SetUpdateContainer says what is left of an update: "running", "created", or nothing.
func (s *Stack) SetUpdateContainer(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.updating = state
}

// Versions returns what each service runs.
func (s *Stack) Versions() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]string{}
	for service, running := range s.images {
		out[service] = running
	}

	return out
}

// Commands returns the docker commands that were run, without those that only look.
func (s *Stack) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.commands)
}

// Env returns the env file.
func (s *Stack) Env(t testing.TB) string {
	t.Helper()

	raw, err := os.ReadFile(s.EnvFile)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

// Wait waits until no update runs.
func (s *Stack) Wait() { s.updates.Wait() }

// Docker returns the launcher of updates for this stack.
func (s *Stack) Docker() updater.Docker {
	return updater.Docker{
		Runner: s, Self: Self, Services: []string{"api", "web", "proxy"}, StateDir: s.StateDir,
		Binary: "/usr/local/bin/ark-updater", HealthURL: s.Health.URL + "/api/v1/health",
	}
}

// Limits are short enough for tests.
func Limits() updater.Limits {
	return updater.Limits{
		Pull: 5 * time.Second, Start: 5 * time.Second, Verify: 300 * time.Millisecond, Between: 5 * time.Millisecond, Settle: 3,
	}
}

// Output answers the commands that say something.
func (s *Stack) Output(ctx context.Context, env []string, args ...string) ([]byte, error) {
	switch {
	case args[0] == "inspect":
		return s.inspect(args[3:])
	case args[0] == "ps" && slices.Contains(args, "--quiet"):
		return s.list(args), nil
	case args[0] == "ps":
		s.mu.Lock()
		defer s.mu.Unlock()

		return []byte(s.updating + "\n"), nil
	case args[0] == "tag":
		s.mu.Lock()
		defer s.mu.Unlock()

		s.commands = append(s.commands, strings.Join(args, " "))

		return nil, nil
	case args[0] == "rm":
		s.SetUpdateContainer("")

		return nil, nil
	case args[0] == "run":
		return nil, s.launch(ctx, args)
	case args[0] == "compose" && slices.Contains(args, "config"):
		return s.imagesOf(env, args)
	default:
		return nil, fmt.Errorf("docker %s: not a command of this test", args[0])
	}
}

func (s *Stack) list(args []string) []byte {
	for _, arg := range args {
		if service, ok := strings.CutPrefix(arg, "label=com.docker.compose.service="); ok {
			return []byte(service + "\n")
		}
	}

	return nil
}

func (s *Stack) inspect(ids []string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []object

	for _, id := range ids {
		service := id
		if id == Self {
			service = "updater"
		}

		running, ok := s.images[service]
		if !ok {
			return nil, errors.New("docker inspect: no such container")
		}

		restarts := 0
		if s.broken[running] == "restart" {
			s.starts++
			restarts = s.starts
		}

		out = append(out, object{
			"Id": service + "@" + running, "Image": "sha256:" + service,
			"Config": object{"Image": "ghcr.io/lein3000zzz/the-ark-" + service + ":" + running, "Labels": object{
				"com.docker.compose.project":                      project,
				"com.docker.compose.service":                      service,
				"com.docker.compose.project.working_dir":          s.Dir,
				"com.docker.compose.project.config_files":         filepath.Join(s.Dir, "docker-compose.yml"),
				"com.docker.compose.project.environment_file":     s.EnvFile,
				"com.docker.compose.container-number":             "1",
				"com.docker.compose.oneoff":                       "False",
				"com.docker.compose.unrelated.to.what.is.checked": "x",
			}},
			"Mounts": []object{
				{"Type": "bind", "Source": socket, "Destination": "/var/run/docker.sock"},
				{"Type": "volume", "Name": Volume, "Source": "/var/lib/docker/volumes/x", "Destination": s.StateDir},
			},
			"NetworkSettings": object{"Networks": object{"the-ark_updates": object{}}},
			"RestartCount":    restarts,
			"State":           object{"Status": "running", "Running": true},
		})
	}

	return json.Marshal(out)
}

// version is what the Compose file would take the version from.
func (s *Stack) version(env []string) (string, error) {
	for _, variable := range env {
		if value, ok := strings.CutPrefix(variable, version+"="); ok {
			return value, nil
		}
	}

	raw, err := os.ReadFile(s.EnvFile)
	if err != nil {
		return "", err
	}

	found := "latest"

	for line := range strings.Lines(string(raw)) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), version+"="); ok {
			found = value
		}
	}

	return found, nil
}

func (s *Stack) imagesOf(env, args []string) ([]byte, error) {
	wanted, err := s.version(env)
	if err != nil {
		return nil, err
	}

	// Compose adds what the services depend on.
	services := object{"postgres": object{"image": "postgres:17-alpine"}}
	for _, service := range args[slices.Index(args, "json")+1:] {
		services[service] = object{"image": "ghcr.io/lein3000zzz/the-ark-" + service + ":" + wanted}
	}

	return json.Marshal(object{"services": services})
}

// launch does the update that a container would.
func (s *Stack) launch(ctx context.Context, args []string) error {
	update, err := updater.ParseApply(args[slices.Index(args, "apply")+1:], io.Discard)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.updating != "" {
		return errors.New("docker run: the name is in use")
	}

	s.updating = "running"
	s.commands = append(s.commands, strings.Join(args, " "))
	hold, ctx := s.hold, context.WithoutCancel(ctx)
	update.Runner, update.Limits = s, Limits()

	s.updates.Go(func() {
		if hold != nil {
			<-hold
		}

		// How it went is in the state.
		_ = update.Do(ctx, io.Discard)

		s.SetUpdateContainer("")
	})

	return nil
}

// Run does what replaces images and containers.
func (s *Stack) Run(ctx context.Context, out io.Writer, env []string, args ...string) error {
	wanted, err := s.version(env)
	if err != nil {
		return err
	}

	pull, up := slices.Index(args, "pull"), slices.Index(args, "up")
	started := ""

	defer func() {
		if started != "" && s.onStart != nil {
			s.onStart(started)
		}
	}()

	s.mu.Lock()
	defer s.mu.Unlock()

	if ctx.Err() != nil {
		return ctx.Err()
	}

	_, _ = io.WriteString(out, s.warning)

	switch {
	case pull > 0:
		s.commands = append(s.commands, wanted+": "+strings.Join(args[pull:], " "))

		if s.missing[wanted] {
			_, _ = fmt.Fprintln(out, "manifest unknown")

			return errors.New("docker compose: exit status 1")
		}
	case up > 0:
		s.commands = append(s.commands, wanted+": "+strings.Join(args[up:], " "))

		if wanted == s.refuse {
			return errors.New("docker compose: exit status 1")
		}

		for _, service := range args[up+1:] {
			if strings.HasPrefix(service, "--") {
				continue
			}

			s.images[service] = wanted

			if service == "api" {
				started = wanted
			}
		}
	default:
		return fmt.Errorf("docker %s: not a command of this test", args[0])
	}

	return nil
}
