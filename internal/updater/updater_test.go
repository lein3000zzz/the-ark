package updater_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/updater"
	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
	"github.com/lein3000zzz/the-ark/internal/updatertest"
)

const token = "0123456789abcdef0123456789abcdef"

func applyTo(stack *updatertest.Stack, version string) updater.Apply {
	return updater.Apply{
		Runner: stack, Version: version, Project: "the-ark", ProjectDir: stack.Dir,
		Files: []string{stack.Dir + "/docker-compose.yml"}, EnvFiles: []string{stack.EnvFile},
		Services: []string{"api", "web", "proxy"}, Self: "updater", HealthURL: stack.Health.URL,
		State: updater.NewState(stack.StateDir), Limits: updatertest.Limits(),
	}
}

func outcome(t *testing.T, stack *updatertest.Stack) protocol.Status {
	t.Helper()

	status, err := updater.NewState(stack.StateDir).Load()
	require.NoError(t, err)

	return status
}

func TestApplySucceeds(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")

	var out strings.Builder
	require.NoError(t, applyTo(stack, "1.1.0").Do(t.Context(), &out))

	assert.Equal(t, []string{
		"1.1.0: pull --quiet api web proxy",
		"1.1.0: up --detach --no-deps api web proxy",
		"1.1.0: pull --quiet updater",
		"1.1.0: up --detach --no-deps updater",
	}, stack.Commands())
	assert.Equal(t, "ARK_SECRET_KEY=x\nARK_VERSION=1.1.0\n", stack.Env(t))
	assert.Equal(t, map[string]string{"api": "1.1.0", "web": "1.1.0", "proxy": "1.1.0", "updater": "1.1.0"}, stack.Versions())

	status := outcome(t, stack)
	assert.Equal(t, protocol.StateSucceeded, status.State)
	assert.Equal(t, "1.1.0", status.TargetVersion)
	assert.Equal(t, "1.0.0", status.PreviousVersion)
	assert.Equal(t, "Updated to 1.1.0", status.Message)
	assert.False(t, status.FinishedAt.Before(status.StartedAt))
	assert.Equal(t, out.String(), status.LogTail)
	assert.Contains(t, status.LogTail, "Pulling the images of 1.1.0\nStarting 1.1.0\nWaiting until api, web, proxy work\n")
}

func TestApplyRollsBack(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		spoil  func(*updatertest.Stack)
		reason string
	}{
		"API is not well":       {func(s *updatertest.Stack) { s.Break("1.1.0", "health") }, "it answered 503"},
		"containers start over": {func(s *updatertest.Stack) { s.Break("1.1.0", "restart") }, "does not stay up"},
		"containers not started": {
			func(s *updatertest.Stack) { s.RefuseToStart("1.1.0") }, "could not be started: docker compose: exit status 1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stack := updatertest.New(t, "1.0.0")
			before := stack.Env(t)
			test.spoil(stack)

			require.ErrorContains(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard), test.reason)

			assert.Equal(t, before, stack.Env(t))
			assert.Equal(t, map[string]string{"api": "1.0.0", "web": "1.0.0", "proxy": "1.0.0", "updater": "1.0.0"}, stack.Versions())

			commands := stack.Commands()
			assert.Equal(t, "1.0.0: up --detach --no-deps api web proxy", commands[len(commands)-1])

			status := outcome(t, stack)
			assert.Equal(t, protocol.StateRolledBack, status.State)
			assert.Contains(t, status.Message, "1.1.0 did not work, so 1.0.0 runs again")
			assert.Contains(t, status.Message, test.reason)
		})
	}
}

// Every second counts while The Ark is away.
func TestApplyDoesNotWaitForWhatKeepsFailing(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	stack.Break("1.1.0", "restart")

	update := applyTo(stack, "1.1.0")
	update.Limits.Verify = time.Hour

	require.ErrorContains(t, update.Do(t.Context(), io.Discard), "it stops again each time it is started")
	assert.Equal(t, protocol.StateRolledBack, outcome(t, stack).State)
}

func TestApplyWhenNothingWorks(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	stack.Break("1.0.0", "health")
	stack.Break("1.1.0", "health")

	require.Error(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard))
	assert.Contains(t, stack.Env(t), "ARK_VERSION=1.0.0\n")

	status := outcome(t, stack)
	assert.Equal(t, protocol.StateFailed, status.State)
	assert.Contains(t, status.Message, "The env file says 1.0.0 again, but that does not work either")
}

func TestApplyChangesNothingWithoutTheImages(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	stack.Unpublish("1.1.0")
	before := stack.Env(t)

	require.ErrorContains(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard), "could not be pulled")

	assert.Equal(t, before, stack.Env(t))
	assert.Equal(t, []string{"1.1.0: pull --quiet api web proxy"}, stack.Commands())

	status := outcome(t, stack)
	assert.Equal(t, protocol.StateFailed, status.State)
	assert.Contains(t, status.Message, "Nothing was changed")
	assert.Contains(t, status.Message, "docker compose: exit status 1: manifest unknown")
	assert.Contains(t, status.LogTail, "manifest unknown")
}

// pinned is a stack whose Compose files do not take the version of an image from the env file.
type pinned struct {
	*updatertest.Stack

	config string
}

func (p pinned) Output(ctx context.Context, env []string, args ...string) ([]byte, error) {
	if slices.Contains(args, "config") {
		return []byte(p.config), nil
	}

	return p.Stack.Output(ctx, env, args...)
}

func TestApplyRefusesABuildFromACheckout(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")

	for config, reason := range map[string]string{
		`{"services":{"api":{"image":"the-ark-api:dev"}}}`:   "the image of api (the-ark-api:dev)",
		`{"services":{"web":{"image":"x:1.1.0"}}}`:           "the image of api (none)",
		`{"services":{"api":{"environment":{"KEY":"hunter2"`: "not what was asked for",
	} {
		update := applyTo(stack, "1.1.0")
		update.Runner = pinned{stack, config}

		err := update.Do(t.Context(), io.Discard)
		require.ErrorContains(t, err, reason)
		assert.NotContains(t, err.Error(), "hunter2")
	}

	assert.Empty(t, stack.Commands())
}

// The env file does not have to say what runs, as after an update that was cut off.
func TestApplyGoesBackToWhatRan(t *testing.T) {
	t.Parallel()

	for _, said := range []string{"1.1.0", "0.9.0", "latest"} {
		stack := updatertest.New(t, "1.0.0")
		require.NoError(t, os.WriteFile(stack.EnvFile, []byte("ARK_SECRET_KEY=x\nARK_VERSION="+said+"\n"), 0o600))
		stack.Break("1.1.0", "health")

		require.Error(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard))
		assert.Equal(t, "ARK_SECRET_KEY=x\nARK_VERSION=1.0.0\n", stack.Env(t), said)
		assert.Equal(t, "1.0.0", stack.Versions()["api"], said)
		assert.Equal(t, "1.0.0", outcome(t, stack).PreviousVersion, said)
		assert.Contains(t, stack.Commands(), "tag sha256:api ghcr.io/lein3000zzz/the-ark-api:1.0.0", said)
	}
}

func TestApplyWithAnEnvFileThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}

	stack := updatertest.New(t, "1.0.0")
	require.NoError(t, os.Chmod(stack.Dir, 0o500))       //nolint:gosec // G302: a directory has to be entered.
	t.Cleanup(func() { _ = os.Chmod(stack.Dir, 0o700) }) //nolint:gosec // G302: see above.

	require.ErrorContains(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard), "Nothing was changed: write beside")
	assert.Equal(t, protocol.StateFailed, outcome(t, stack).State)
	assert.Equal(t, []string{"1.1.0: pull --quiet api web proxy"}, stack.Commands())
}

func TestNothingOfTheEnvFileGetsIntoTheLog(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	require.NoError(t, os.WriteFile(stack.EnvFile,
		[]byte("ARK_SECRET_KEY='hunter2-key'\nexport POSTGRES_PASSWORD=pa$sw0rd\nARK_LOG_LEVEL=info\nARK_VERSION=1.0.0\n"), 0o600))
	stack.Warn("level=warning msg=\"The \\\"sw0rd\\\" variable is not set.\"\ninfo: hunter2-key and pa$sw0rd\n")
	stack.Unpublish("1.2.0")

	var out strings.Builder

	require.NoError(t, applyTo(stack, "1.1.0").Do(t.Context(), &out))
	first := outcome(t, stack)
	require.Error(t, applyTo(stack, "1.2.0").Do(t.Context(), &out))
	second := outcome(t, stack)

	for _, text := range []string{out.String(), first.LogTail, first.Message, second.LogTail, second.Message} {
		assert.NotContains(t, text, "sw0rd")
		assert.NotContains(t, text, "hunter2")
	}

	assert.Contains(t, first.LogTail, "info: ••• and •••\n")
}

func TestApplyGoesBackToLatest(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "latest")
	require.NoError(t, os.WriteFile(stack.EnvFile, []byte("ARK_SECRET_KEY=x\n"), 0o600))
	stack.Break("1.1.0", "health")

	require.Error(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard))
	assert.Equal(t, "ARK_SECRET_KEY=x\n", stack.Env(t))
	assert.Equal(t, "latest", stack.Versions()["api"])
	assert.Equal(t, "latest", outcome(t, stack).PreviousVersion)
}

func TestApplyGoesBackWhenItIsCutOff(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	stack.Break("1.1.0", "health")

	ctx, cancel := context.WithCancel(t.Context())
	stack.OnStart(func(string) { cancel() })

	require.Error(t, applyTo(stack, "1.1.0").Do(ctx, io.Discard))
	assert.Equal(t, "1.0.0", stack.Versions()["api"])
	assert.Equal(t, protocol.StateRolledBack, outcome(t, stack).State)
}

func TestApplySucceedsWithoutTheUpdater(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	// The images were there when they were pulled, but that of the updater is not.
	stack.OnStart(stack.Unpublish)

	require.NoError(t, applyTo(stack, "1.1.0").Do(t.Context(), io.Discard))
	assert.Equal(t, "1.0.0", stack.Versions()["updater"])

	status := outcome(t, stack)
	assert.Equal(t, protocol.StateSucceeded, status.State)
	assert.Contains(t, status.Message, "The updater itself stays as it was")
}

func TestApplyTakesOnlyVersions(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")

	for _, version := range []string{"", "latest", "v1.1.0", "1.1.0 --pull always", "1.1.0\nARK_SECRET_KEY=y", "1.1.0;id", "$(id)", "--help"} {
		require.ErrorContains(t, applyTo(stack, version).Do(t.Context(), io.Discard), "is not a version", version)
	}

	update := applyTo(stack, "1.1.0")
	update.Services = []string{"api", "--privileged"}
	require.ErrorContains(t, update.Do(t.Context(), io.Discard), "is not the name of a service")

	assert.Empty(t, stack.Commands())
	assert.Equal(t, protocol.StateIdle, outcome(t, stack).State)
}

func TestParseApply(t *testing.T) {
	t.Parallel()

	args := []string{
		"--version", "1.1.0", "--project", "the-ark", "--project-directory", "/srv/ark", "--state", "/state", "--self", "updater",
		"--health-url", "http://api:8080/", "--file", "a.yml", "--file", "b.yml", "--env-file", ".env", "--service", "api",
	}

	update, err := updater.ParseApply(args, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.yml", "b.yml"}, update.Files)
	assert.Equal(t, updater.DefaultLimits(), update.Limits)

	for name, wrong := range map[string][]string{
		"nothing":       nil,
		"no state":      args[:6],
		"an argument":   append(slices.Clone(args), "extra"),
		"unknown flag":  append(slices.Clone(args), "--privileged"),
		"not a version": append(slices.Clone(args), "--version", "1.1.0 x"),
	} {
		_, err := updater.ParseApply(wrong, io.Discard)
		require.Error(t, err, name)
	}
}

func TestLaunch(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	require.NoError(t, stack.Docker().Launch(t.Context(), "1.1.0"))
	stack.Wait()

	assert.Equal(t, strings.Join([]string{
		"run --detach --rm --name the-ark-update --label ark.update=1.1.0 --network the-ark_updates",
		"--workdir " + stack.Dir + " --entrypoint /usr/local/bin/ark-updater",
		"--mount type=bind,source=/run/docker.sock,target=/var/run/docker.sock",
		"--mount type=volume,source=the-ark_updater-state,target=" + stack.StateDir,
		"--mount type=bind,source=" + stack.Dir + ",target=" + stack.Dir,
		"sha256:updater apply --version 1.1.0 --project the-ark --project-directory " + stack.Dir,
		"--state " + stack.StateDir + " --health-url " + stack.Health.URL + "/api/v1/health",
		"--file " + stack.Dir + "/docker-compose.yml --env-file " + stack.EnvFile,
		"--service api --service web --service proxy --self updater",
	}, " "), stack.Commands()[0])
	assert.Equal(t, protocol.StateSucceeded, outcome(t, stack).State)
}

func TestLaunchClearsWhatIsLeftOver(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	stack.SetUpdateContainer("running")
	require.ErrorContains(t, stack.Docker().Launch(t.Context(), "1.1.0"), "running already")

	stack.SetUpdateContainer("created")
	require.NoError(t, stack.Docker().Launch(t.Context(), "1.1.0"))
}

// edited is a stack whose containers look different.
type edited struct {
	*updatertest.Stack

	from, to string
}

func (e edited) Output(ctx context.Context, env []string, args ...string) ([]byte, error) {
	out, err := e.Stack.Output(ctx, env, args...)
	if args[0] == "inspect" || e.from == "" {
		out = []byte(strings.ReplaceAll(string(out), e.from, e.to))
	}

	return out, err
}

func TestLaunchRefuses(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ from, to, reason string }{
		"another container":  {`"com.docker.compose.project":`, `"x":`, "was not started by Docker Compose"},
		"no env file":        {`project.environment_file":`, `x":`, "without --env-file"},
		"no Compose file":    {`project.config_files":`, `x":`, "does not say how"},
		"no socket":          {`"/var/run/docker.sock"`, `"/x"`, "nothing mounted at /var/run/docker.sock"},
		"no volume":          {`"Name":"` + updatertest.Volume + `","Source":"/var/lib/docker/volumes/x"`, `"Source":""`, "nothing mounted at"},
		"in the root":        {"/docker-compose.yml", "/docker-compose.yml,/x.yml", "move it out of the root directory"},
		"a relative file":    {"/docker-compose.yml", "/docker-compose.yml,x.yml", "cannot mount"},
		"what mounts cannot": {"/docker-compose.yml", `/a\"b/docker-compose.yml`, "cannot mount"},
		"no network":         {`"the-ark_updates":{}`, "", "no network in common"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stack := updatertest.New(t, "1.0.0")
			docker := stack.Docker()
			docker.Runner = edited{stack, test.from, test.to}

			require.ErrorContains(t, docker.Launch(t.Context(), "1.1.0"), test.reason)
			assert.Empty(t, stack.Commands())
		})
	}
}

func newServer(t *testing.T, launcher updater.Launcher, stateDir string) *httptest.Server {
	t.Helper()

	server, err := updater.NewServer(updater.ServerOptions{
		Token: token, Launcher: launcher, State: updater.NewState(stateDir), Log: logging.Noop(),
	})
	require.NoError(t, err)

	listening := httptest.NewServer(server.Handler())
	t.Cleanup(listening.Close)

	return listening
}

func ask(t *testing.T, server *httptest.Server, method, path, authorization, body string) (int, string) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(body))
	require.NoError(t, err)

	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}

	response, err := server.Client().Do(request)
	require.NoError(t, err)

	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return response.StatusCode, string(raw)
}

func TestServerNeedsALongToken(t *testing.T) {
	t.Parallel()

	for _, short := range []string{"", token[:31]} {
		_, err := updater.NewServer(updater.ServerOptions{Token: short, Log: logging.Noop()})
		require.ErrorContains(t, err, "at least 32 characters")
	}
}

func TestServerAsksForTheToken(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	server := newServer(t, stack.Docker(), stack.StateDir)

	code, _ := ask(t, server, http.MethodGet, protocol.PathHealth, "", "")
	assert.Equal(t, http.StatusOK, code)

	for _, authorization := range []string{
		"", "Bearer", "Bearer ", token, "Basic " + token, "bearer " + token, "Bearer " + token[:31], "Bearer " + token + "x",
		"Bearer " + strings.Repeat("x", 32),
	} {
		code, body := ask(t, server, http.MethodGet, protocol.PathStatus, authorization, "")
		assert.Equal(t, http.StatusUnauthorized, code, authorization)
		assert.NotContains(t, body, "idle")

		code, _ = ask(t, server, http.MethodPost, protocol.PathApply, authorization, `{"version":"1.1.0"}`)
		assert.Equal(t, http.StatusUnauthorized, code, authorization)
	}

	assert.Empty(t, stack.Commands())
}

func TestServerTakesOnlyVersions(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	server := newServer(t, stack.Docker(), stack.StateDir)

	for _, body := range []string{
		"", "1.1.0", `{}`, `{"version":"latest"}`, `{"version":"v1.1.0"}`, `{"version":"1.1.0 --help"}`,
		`{"version":"1.1.0\nX=1"}`, `{"version":"1.1.0","services":["postgres"]}`, `{"version":"1.1.0"}{}`,
		`{"version":"` + strings.Repeat("1", 2000) + `"}`,
	} {
		code, _ := ask(t, server, http.MethodPost, protocol.PathApply, "Bearer "+token, body)
		assert.Equal(t, http.StatusBadRequest, code, body)
	}

	assert.Empty(t, stack.Commands())
}

func TestServerRunsOneUpdateAtATime(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	release := stack.Hold()
	server := newServer(t, stack.Docker(), stack.StateDir)

	var (
		group sync.WaitGroup
		mu    sync.Mutex
		codes = map[int]int{}
	)

	for range 8 {
		group.Go(func() {
			code, _ := ask(t, server, http.MethodPost, protocol.PathApply, "Bearer "+token, `{"version":"1.1.0"}`)

			mu.Lock()
			defer mu.Unlock()

			codes[code]++
		})
	}

	group.Wait()
	assert.Equal(t, map[int]int{http.StatusAccepted: 1, http.StatusConflict: 7}, codes)

	_, body := ask(t, server, http.MethodGet, protocol.PathStatus, "Bearer "+token, "")

	var status protocol.Status
	require.NoError(t, json.Unmarshal([]byte(body), &status))
	assert.Equal(t, protocol.StateRunning, status.State)
	assert.Equal(t, "1.1.0", status.TargetVersion)

	// The one that takes the place of this one knows of it as well.
	next := newServer(t, stack.Docker(), stack.StateDir)
	code, _ := ask(t, next, http.MethodPost, protocol.PathApply, "Bearer "+token, `{"version":"1.2.0"}`)
	assert.Equal(t, http.StatusConflict, code)

	release()
	stack.Wait()

	_, body = ask(t, next, http.MethodGet, protocol.PathStatus, "Bearer "+token, "")
	require.NoError(t, json.Unmarshal([]byte(body), &status))
	assert.Equal(t, protocol.StateSucceeded, status.State)

	code, _ = ask(t, next, http.MethodPost, protocol.PathApply, "Bearer "+token, `{"version":"1.2.0"}`)
	assert.Equal(t, http.StatusAccepted, code)
}

func TestUpdateThatWasCutOffHasFailed(t *testing.T) {
	t.Parallel()

	stack := updatertest.New(t, "1.0.0")
	state := updater.NewState(stack.StateDir)
	require.NoError(t, state.Save(protocol.Status{State: protocol.StateRunning, TargetVersion: "1.1.0"}))

	server := newServer(t, stack.Docker(), stack.StateDir)

	stack.SetUpdateContainer("running")

	_, body := ask(t, server, http.MethodGet, protocol.PathStatus, "Bearer "+token, "")
	assert.Contains(t, body, `"state":"running"`)

	stack.SetUpdateContainer("")

	_, body = ask(t, server, http.MethodGet, protocol.PathStatus, "Bearer "+token, "")
	assert.Contains(t, body, `"state":"failed"`)
	assert.Contains(t, body, "cut off")
	assert.Equal(t, protocol.StateFailed, outcome(t, stack).State)
}

type brokenLauncher struct{}

func (brokenLauncher) Launch(context.Context, string) error  { return errors.New("no socket") }
func (brokenLauncher) Running(context.Context) (bool, error) { return false, nil }

func TestUpdateThatCannotStartLeavesTheLastOne(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	before := protocol.Status{State: protocol.StateSucceeded, TargetVersion: "1.0.0"}
	require.NoError(t, updater.NewState(dir).Save(before))

	server := newServer(t, brokenLauncher{}, dir)
	code, body := ask(t, server, http.MethodPost, protocol.PathApply, "Bearer "+token, `{"version":"1.1.0"}`)
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.JSONEq(t, `{"error":"no socket"}`, body)

	after, err := updater.NewState(dir).Load()
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
