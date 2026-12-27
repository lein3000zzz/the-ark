package updater

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/semver"
	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
)

// Limits are how long the parts of an update may take.
type Limits struct {
	Pull   time.Duration
	Start  time.Duration
	Verify time.Duration
	// Between is the time between two looks at the containers, and Settle how many in a row
	// have to be good. One that starts, fails and starts again looks fine in between.
	Between time.Duration
	Settle  int
}

// DefaultLimits are the limits of a real update.
func DefaultLimits() Limits {
	return Limits{
		Pull: 20 * time.Minute, Start: 3 * time.Minute, Verify: 90 * time.Second, Between: 2 * time.Second, Settle: 3,
	}
}

// maxRestarts is how often a container may be started again before nobody waits for it any more.
// Docker does that ever more slowly, so this many mean that it fails each time.
const maxRestarts = 5

// probeTimeout is how long the API may take for its health report.
const probeTimeout = 5 * time.Second

// Apply is one update. It pulls the images before it touches anything, keeps the version in
// the env file, replaces the containers and looks whether they work. If they do not, it goes
// back to the version before.
type Apply struct {
	Runner     Runner
	Version    string
	Project    string
	ProjectDir string
	Files      []string
	EnvFiles   []string
	Services   []string
	// Self is the updater's own service. It comes last, as well as it can.
	Self      string
	HealthURL string
	State     State
	Limits    Limits
}

// ParseApply reads the arguments that Docker starts an update with.
func ParseApply(args []string, complaints io.Writer) (Apply, error) {
	var (
		a     = Apply{Runner: CLI{}, Limits: DefaultLimits()}
		state string
	)

	flags := flag.NewFlagSet("apply", flag.ContinueOnError)
	flags.SetOutput(complaints)
	flags.StringVar(&a.Version, "version", "", "the version to update to, such as 1.2.3")
	flags.StringVar(&a.Project, "project", "", "the Compose project")
	flags.StringVar(&a.ProjectDir, "project-directory", "", "its directory")
	flags.StringVar(&a.Self, "self", "", "the updater's own service, which comes last")
	flags.StringVar(&a.HealthURL, "health-url", "", "what answers 200 once the API works")
	flags.StringVar(&state, "state", "", "the directory that keeps how it goes")
	flags.Var((*repeated)(&a.Files), "file", "a Compose file, once for each")
	flags.Var((*repeated)(&a.EnvFiles), "env-file", "an env file, once for each; the version goes into the last")
	flags.Var((*repeated)(&a.Services), "service", "a service to update, once for each, the API first")

	if err := flags.Parse(args); err != nil {
		return Apply{}, err
	}

	if flags.NArg() > 0 {
		return Apply{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	if state == "" {
		return Apply{}, errors.New("--state is required")
	}

	a.State = NewState(state)

	return a, a.validate()
}

// repeated is a flag that is given once for each value.
type repeated []string

func (r *repeated) String() string { return strings.Join(*r, ",") }

func (r *repeated) Set(value string) error {
	*r = append(*r, value)

	return nil
}

func (a Apply) validate() error {
	if _, ok := semver.Parse(a.Version); !ok {
		return fmt.Errorf("%q is not a version, such as 1.2.3", a.Version)
	}

	if a.Project == "" || a.ProjectDir == "" || a.HealthURL == "" ||
		len(a.Files) == 0 || len(a.EnvFiles) == 0 || len(a.Services) == 0 {
		return errors.New("an update needs a project and its directory, files, env files, services and a health URL")
	}

	return checkServices(a.Services)
}

// serviceName is what Compose allows. What starts with a dash would be read as a flag.
var serviceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func checkServices(services []string) error {
	if len(services) == 0 {
		return errors.New("there are no services to update: check ARK_UPDATER_SERVICES")
	}

	for _, service := range services {
		if !serviceName.MatchString(service) {
			return fmt.Errorf("%q is not the name of a service: check ARK_UPDATER_SERVICES", service)
		}
	}

	return nil
}

// Do runs the update, saves how it goes in State, and writes what it does to out. It returns an
// error unless the update succeeded.
func (a Apply) Do(ctx context.Context, out io.Writer) error {
	if err := a.validate(); err != nil {
		return err
	}

	status, err := a.State.Load()
	if err != nil || status.State != protocol.StateRunning || status.TargetVersion != a.Version {
		status = protocol.Status{StartedAt: time.Now().UTC()}
	}

	status.State, status.TargetVersion = protocol.StateRunning, a.Version

	record := &journal{state: a.State, status: status}
	run := &run{Apply: a, journal: record, out: io.MultiWriter(out, record)}

	state, message := run.update(ctx)

	run.say("%s", message)
	record.change(func(status *protocol.Status) {
		status.State, status.Message, status.FinishedAt = state, message, time.Now().UTC()
	})

	if state != protocol.StateSucceeded {
		return errors.Join(errors.New(message), record.failure)
	}

	return record.failure
}

// run is an update that is under way.
type run struct {
	Apply

	journal *journal
	out     io.Writer

	// secrets must not get into the log.
	secrets []string
	file    *envFile
	// previous is the version that ran before, and images are what its containers were
	// started from, by service.
	previous string
	images   map[string]image
}

// image is a name, and the ID of what it stood for when a container was started from it.
type image struct{ name, id string }

func (r *run) say(format string, args ...any) { _, _ = fmt.Fprintf(r.out, format+"\n", args...) }

// step tells what comes next, in the status as well.
func (r *run) step(format string, args ...any) {
	message := fmt.Sprintf(format, args...)

	r.say("%s", message)
	r.journal.change(func(status *protocol.Status) { status.Message = message })
}

func (r *run) update(ctx context.Context) (state, message string) {
	if err := r.prepare(ctx); err != nil {
		return protocol.StateFailed, fmt.Sprintf("Nothing was changed: %v", err)
	}

	r.step("Starting %s", r.Version)

	// It is replaced in one step at the very end, so after a failure it is as it was.
	if err := r.file.set(r.Version); err != nil {
		return protocol.StateFailed, fmt.Sprintf("Nothing was changed: %v", err)
	}

	if err := r.start(ctx); err != nil {
		return r.goBack(ctx, err)
	}

	return protocol.StateSucceeded, "Updated to " + r.Version + r.updateSelf(ctx)
}

// prepare does everything that can fail before anything is changed.
func (r *run) prepare(ctx context.Context) error {
	for _, path := range r.EnvFiles {
		file, err := openEnvFile(path)
		if err != nil {
			return err
		}

		r.file, r.secrets = file, append(r.secrets, secretsIn(file.original)...)
	}

	if err := r.remember(ctx); err != nil {
		return err
	}

	r.journal.change(func(status *protocol.Status) { status.PreviousVersion = r.previous })

	if err := r.checkImages(ctx); err != nil {
		return err
	}

	r.step("Pulling the images of %s", r.Version)

	ctx, cancel := context.WithTimeout(ctx, r.Limits.Pull)
	defer cancel()

	if err := r.compose(ctx, r.target(), append([]string{"pull", "--quiet"}, r.Services...)...); err != nil {
		return fmt.Errorf("the images could not be pulled: %w", err)
	}

	return nil
}

// tagName is what a tag looks like, which goes into the env file when it is gone back to.
var tagName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// remember notes what runs now. The env file does not have to say that: an update may have been
// cut off, or somebody has changed it without starting anything.
func (r *run) remember(ctx context.Context) error {
	r.images = map[string]image{}

	for _, service := range r.Services {
		found, err := containersOf(ctx, r.Runner, r.Project, service)
		if err != nil {
			return err
		}

		if len(found) == 0 {
			return fmt.Errorf("%s has no container to update", service)
		}

		r.images[service] = image{name: found[0].Config.Image, id: found[0].Image}
	}

	name := r.images[r.Services[0]].name
	r.previous = defaultVersion

	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		r.previous = name[colon+1:]
	}

	if !tagName.MatchString(r.previous) {
		return fmt.Errorf("the version of %s, which runs now, cannot be told", name)
	}

	return nil
}

// checkImages makes sure that the version decides what runs. It does not for images that were
// built from a checkout, or that a Compose file pins.
func (r *run) checkImages(ctx context.Context) error {
	// Not config --images, which lists what the services depend on as well.
	out, err := r.Runner.Output(ctx, r.target(),
		slices.Concat(r.composeArgs(), []string{"config", "--format", "json"}, r.Services)...)
	if err != nil {
		// What Compose says about it quotes the env file.
		return errors.New("Docker Compose cannot read the Compose files or the env file: run docker compose config on the machine to see why")
	}

	var config struct {
		Services map[string]struct {
			Image string `json:"image"`
		} `json:"services"`
	}

	if json.Unmarshal(out, &config) != nil {
		// The error could quote what is in there, passwords included.
		return errors.New("docker compose config: this is not what was asked for")
	}

	for _, service := range r.Services {
		if image := config.Services[service].Image; !strings.HasSuffix(image, ":"+r.Version) {
			return fmt.Errorf("the image of %s (%s) does not take its version from %s, as when it was built from a checkout",
				service, cmp.Or(image, "none"), versionVariable)
		}
	}

	return nil
}

// target is the environment in which the version is the new one, whatever the env file says.
func (r *run) target() []string { return []string{versionVariable + "=" + r.Version} }

// start replaces the containers with those that the env file asks for now, and nothing else,
// and waits until they work.
func (r *run) start(ctx context.Context) error {
	starting, cancel := context.WithTimeout(ctx, r.Limits.Start)
	defer cancel()

	if err := r.compose(starting, nil, append([]string{"up", "--detach", "--no-deps"}, r.Services...)...); err != nil {
		return fmt.Errorf("the containers could not be started: %w", err)
	}

	r.step("Waiting until %s work", strings.Join(r.Services, ", "))

	return r.verify(ctx)
}

// goBack puts the version before in place again. It goes on when the update was cut off.
func (r *run) goBack(ctx context.Context, cause error) (state, message string) {
	ctx = context.WithoutCancel(ctx)

	r.step("Going back to %s, as %s does not work: %v", r.previous, r.Version, cause)

	// A name such as latest may stand for something else by now than what ran.
	for _, service := range r.Services {
		if _, err := r.Runner.Output(ctx, nil, "tag", r.images[service].id, r.images[service].name); err != nil {
			r.say("The image of %s stays as it is named: %v", service, err)
		}
	}

	if err := r.file.restore(r.previous); err != nil {
		return protocol.StateFailed, fmt.Sprintf(
			"%s does not work: %v. Going back failed too: %v. Set %s=%s in the env file and start the stack by hand",
			r.Version, cause, err, versionVariable, r.previous)
	}

	if err := r.start(ctx); err != nil {
		return protocol.StateFailed, fmt.Sprintf("%s does not work: %v. The env file says %s again, but that does not work either: %v",
			r.Version, cause, r.previous, err)
	}

	return protocol.StateRolledBack, fmt.Sprintf("%s did not work, so %s runs again: %v", r.Version, r.previous, cause)
}

// updateSelf returns what to add to the message.
func (r *run) updateSelf(ctx context.Context) string {
	if r.Self == "" {
		return ""
	}

	r.step("Updating the updater")

	ctx, cancel := context.WithTimeout(ctx, r.Limits.Pull)
	defer cancel()

	err := r.compose(ctx, nil, "pull", "--quiet", r.Self)
	if err == nil {
		err = r.compose(ctx, nil, "up", "--detach", "--no-deps", r.Self)
	}

	if err != nil {
		return fmt.Sprintf(". The updater itself stays as it was: %v", err)
	}

	return ""
}

func (r *run) compose(ctx context.Context, env []string, args ...string) error {
	var said bytes.Buffer

	clean := &redactor{out: io.MultiWriter(r.out, &said), secrets: r.secrets}
	err := errors.Join(r.Runner.Run(ctx, clean, env, append(r.composeArgs(), args...)...), clean.Close())
	if err == nil {
		return nil
	}

	if reason := lastLine(said.String()); reason != "" {
		return fmt.Errorf("%w: %s", err, reason)
	}

	return err
}

// lastLine is where docker says why it gives up.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(printable([]byte(text))), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}

// composeArgs begin every docker compose command for the project.
func (r *run) composeArgs() []string {
	args := []string{
		"compose", "--ansi", "never", "--progress", "plain",
		"--project-name", r.Project, "--project-directory", r.ProjectDir,
	}
	args = appendEach(args, "--file", r.Files)

	return appendEach(args, "--env-file", r.EnvFiles)
}

// verify waits until the API reports that it is well and every container runs, a few times in a
// row, or returns what is wrong.
func (r *run) verify(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.Limits.Verify)
	defer cancel()

	var (
		good    int
		running string
		last    = errors.New("there was no time to look")
		// before has the restarts from before this look began, by container.
		before = map[string]int{}
	)

	for {
		now, err := r.look(ctx, before)

		switch {
		case errors.Is(err, errKeepsFailing):
			return err
		case err != nil && ctx.Err() != nil:
			// Cut off rather than answered: what was wrong before says more.
			return fmt.Errorf("not within %s: %w", r.Limits.Verify, last)
		case err != nil:
			good, last = 0, err
		case now != running:
			// The first good look, or a container was started again since the last.
			good, running, last = 1, now, errors.New("the containers do not stay up")
		default:
			good++
		}

		if good >= r.Limits.Settle {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("not within %s: %w", r.Limits.Verify, last)
		case <-time.After(r.Limits.Between):
		}
	}
}

var errKeepsFailing = errors.New("it stops again each time it is started")

// look returns which containers run, or what is wrong with one.
func (r *run) look(ctx context.Context, before map[string]int) (running string, err error) {
	var seen []string

	for _, service := range r.Services {
		found, err := containersOf(ctx, r.Runner, r.Project, service)
		if err != nil {
			return "", err
		}

		if len(found) == 0 {
			return "", fmt.Errorf("%s has no container", service)
		}

		for _, c := range found {
			if _, known := before[c.ID]; !known {
				before[c.ID] = c.RestartCount
			}

			switch {
			case c.RestartCount-before[c.ID] >= maxRestarts:
				return "", fmt.Errorf("%s does not stay up: %w", service, errKeepsFailing)
			case !c.State.Running || c.State.Restarting:
				return "", fmt.Errorf("%s is %s", service, c.State.Status)
			case c.State.Health != nil && c.State.Health.Status != "healthy" && c.State.Health.Status != "none":
				return "", fmt.Errorf("%s is %s", service, c.State.Health.Status)
			}

			seen = append(seen, fmt.Sprintf("%s/%d", c.ID, c.RestartCount))
		}
	}

	if err := probe(ctx, r.HealthURL); err != nil {
		return "", err
	}

	slices.Sort(seen)

	return strings.Join(seen, " "), nil
}

func probe(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return fmt.Errorf("the health URL is not valid: %w", err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("the API does not answer: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the API reports that it is not well: it answered %d", response.StatusCode)
	}

	return nil
}
