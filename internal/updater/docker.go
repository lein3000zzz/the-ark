package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"
	"strings"
)

// The labels that Docker Compose puts on each container, with how it was started. The paths are
// those of the machine.
const (
	labelProject     = "com.docker.compose.project"
	labelService     = "com.docker.compose.service"
	labelOneOff      = "com.docker.compose.oneoff"
	labelConfigFiles = "com.docker.compose.project.config_files"
	labelWorkingDir  = "com.docker.compose.project.working_dir"
	labelEnvFiles    = "com.docker.compose.project.environment_file"
)

const (
	socketPath = "/var/run/docker.sock"
	// dockerConfigPath is where the docker command looks for sign-ins to registries.
	dockerConfigPath = "/root/.docker"
)

// Runner runs the docker command.
type Runner interface {
	// Output returns what it printed, or an error with its complaint. The variables in env are
	// added to its environment.
	Output(ctx context.Context, env []string, args ...string) ([]byte, error)
	// Run is Output for what takes longer: it writes what docker prints to out, as it comes.
	Run(ctx context.Context, out io.Writer, env []string, args ...string) error
}

// CLI runs the docker command of the PATH. The arguments go to it as they are, as no shell is
// involved.
type CLI struct{}

// Output returns what docker printed.
func (CLI) Output(ctx context.Context, env []string, args ...string) ([]byte, error) {
	var complaint bytes.Buffer

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stderr = &complaint
	cmd.Env = append(cmd.Environ(), env...)

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(complaint.String()))
	}

	return out, nil
}

// Run writes what docker prints to out.
func (CLI) Run(ctx context.Context, out io.Writer, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(cmd.Environ(), env...)

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker %s: %w", args[0], err)
	}

	return nil
}

// Docker starts updates of the Compose project that the updater belongs to. Each runs in a
// container of its own, from the updater's image, so that it goes on when the updater is
// replaced along with the rest.
type Docker struct {
	Runner Runner
	// Self is the updater's container. Docker makes its ID the host name.
	Self string
	// Services are what is updated. The first is the API.
	Services []string
	// StateDir is where the updater's volume with the State is.
	StateDir string
	// Binary is the updater's path in its image.
	Binary string
	// HealthURL answers 200 once the API works.
	HealthURL string
}

type container struct {
	ID     string `json:"Id"`
	Image  string `json:"Image"`
	Config struct {
		// Image is the name it was started with, and Image above the ID of what that was.
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
	} `json:"NetworkSettings"`
	RestartCount int `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Restarting bool   `json:"Restarting"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

// mount returns the --mount that gives another container what this one has at a path.
func (c container) mount(destination string) (string, bool) {
	for _, m := range c.Mounts {
		switch {
		case m.Destination != destination:
		case m.Type == "volume" && m.Name != "":
			return "type=volume,source=" + m.Name + ",target=" + destination, true
		case m.Source != "":
			return bind(m.Source, destination), true
		}
	}

	return "", false
}

func bind(source, target string) string { return "type=bind,source=" + source + ",target=" + target }

func inspect(ctx context.Context, runner Runner, ids ...string) ([]container, error) {
	out, err := runner.Output(ctx, nil, append([]string{"inspect", "--type", "container"}, ids...)...)
	if err != nil {
		return nil, err
	}

	var found []container
	if err := json.Unmarshal(out, &found); err != nil || len(found) != len(ids) {
		return nil, errors.New("docker inspect: this is not what was asked for")
	}

	return found, nil
}

// containersOf lists the containers of a service, stopped ones too.
func containersOf(ctx context.Context, runner Runner, project, service string) ([]container, error) {
	out, err := runner.Output(ctx, nil, "ps", "--all", "--quiet", "--no-trunc",
		"--filter", "label="+labelProject+"="+project,
		"--filter", "label="+labelService+"="+service,
		"--filter", "label="+labelOneOff+"=False")
	if err != nil {
		return nil, err
	}

	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}

	return inspect(ctx, runner, ids...)
}

// plan is how the update has to be started.
type plan struct {
	name string
	args []string
}

// Launch starts an update to version and does not wait for it.
func (d Docker) Launch(ctx context.Context, version string) error {
	plan, err := d.plan(ctx, version)
	if err != nil {
		return err
	}

	state, err := d.stateOf(ctx, plan.name)
	if err != nil {
		return err
	}

	switch state {
	case "":
	case "running":
		return errRunning
	default:
		// Left over from when Docker itself was stopped during an update.
		if _, err := d.Runner.Output(ctx, nil, "rm", "--force", plan.name); err != nil {
			return err
		}
	}

	_, err = d.Runner.Output(ctx, nil, plan.args...)

	return err
}

// Running says whether the container of an update is at work.
func (d Docker) Running(ctx context.Context) (bool, error) {
	self, err := d.self(ctx)
	if err != nil {
		return false, err
	}

	state, err := d.stateOf(ctx, containerName(self.Config.Labels[labelProject]))

	return state == "running", err
}

func containerName(project string) string { return project + "-update" }

// stateOf returns what a container is doing, or nothing if there is none of this name.
func (d Docker) stateOf(ctx context.Context, name string) (string, error) {
	out, err := d.Runner.Output(ctx, nil, "ps", "--all", "--filter", "name=^/"+name+"$", "--format", "{{.State}}")

	return strings.TrimSpace(string(out)), err
}

func (d Docker) self(ctx context.Context) (container, error) {
	found, err := inspect(ctx, d.Runner, d.Self)
	if err != nil {
		return container{}, fmt.Errorf("the updater cannot find its own container: %w", err)
	}

	if found[0].Config.Labels[labelProject] == "" {
		return container{}, errors.New("the updater was not started by Docker Compose, along with the rest")
	}

	return found[0], nil
}

func (d Docker) plan(ctx context.Context, version string) (plan, error) {
	if err := checkServices(d.Services); err != nil {
		return plan{}, err
	}

	self, err := d.self(ctx)
	if err != nil {
		return plan{}, err
	}

	project := self.Config.Labels[labelProject]

	found, err := containersOf(ctx, d.Runner, project, d.Services[0])
	if err != nil {
		return plan{}, err
	}

	if len(found) == 0 {
		return plan{}, fmt.Errorf("the project %s has no container of %s", project, d.Services[0])
	}

	how, err := startedWith(found[0])
	if err != nil {
		return plan{}, err
	}

	network, err := sharedNetwork(self, found[0])
	if err != nil {
		return plan{}, err
	}

	name := containerName(project)
	// Without a restart policy: an update that was cut off must not begin again by itself.
	args := []string{
		"run", "--detach", "--rm", "--name", name, "--label", "ark.update=" + version, "--network", network,
		"--workdir", how.dir, "--entrypoint", d.Binary,
	}

	for _, needed := range []string{socketPath, d.StateDir} {
		mount, ok := self.mount(needed)
		if !ok {
			return plan{}, fmt.Errorf("the updater has nothing mounted at %s", needed)
		}

		args = append(args, "--mount", mount)
	}

	if mount, ok := self.mount(dockerConfigPath); ok {
		args = append(args, "--mount", mount+",readonly")
	}

	for _, mount := range how.mounts() {
		args = append(args, "--mount", mount)
	}

	args = append(args, self.Image, "apply",
		"--version", version, "--project", project, "--project-directory", how.dir,
		"--state", d.StateDir, "--health-url", d.HealthURL)
	args = appendEach(args, "--file", how.files)
	args = appendEach(args, "--env-file", how.envFiles)
	args = appendEach(args, "--service", d.Services)

	if own := self.Config.Labels[labelService]; own != "" && !slices.Contains(d.Services, own) {
		args = append(args, "--self", own)
	}

	return plan{name: name, args: args}, nil
}

func appendEach(args []string, flag string, values []string) []string {
	for _, value := range values {
		args = append(args, flag, value)
	}

	return args
}

// sharedNetwork returns a network on which the update can reach the API.
func sharedNetwork(self, api container) (string, error) {
	var shared []string

	for name := range self.NetworkSettings.Networks {
		if _, ok := api.NetworkSettings.Networks[name]; ok {
			shared = append(shared, name)
		}
	}

	if len(shared) == 0 {
		return "", errors.New("the updater has no network in common with the API")
	}

	return slices.Min(shared), nil
}

// compose is how the project was started.
type compose struct {
	dir      string
	files    []string
	envFiles []string
}

func startedWith(c container) (compose, error) {
	labels := c.Config.Labels
	how := compose{
		dir:      labels[labelWorkingDir],
		files:    splitList(labels[labelConfigFiles]),
		envFiles: splitList(labels[labelEnvFiles]),
	}

	if how.dir == "" || len(how.files) == 0 {
		return compose{}, errors.New("the API's container does not say how Docker Compose started it")
	}

	if len(how.envFiles) == 0 {
		return compose{}, errors.New("the stack was started without --env-file, which is where the version is kept")
	}

	for _, name := range slices.Concat([]string{how.dir}, how.files, how.envFiles) {
		// Neither the root directory nor what a mount cannot be written with.
		if !path.IsAbs(name) || path.Clean(name) == "/" || strings.ContainsAny(name, "\",\n") {
			return compose{}, fmt.Errorf("the stack was started with %q, which the updater cannot mount", name)
		}
	}

	for _, name := range slices.Concat(how.files, how.envFiles) {
		if path.Dir(name) == "/" {
			return compose{}, fmt.Errorf("the stack was started with %q: move it out of the root directory", name)
		}
	}

	return how, nil
}

// mounts gives the update the files at the paths they have on the machine, as Compose resolves
// others relative to them. Only the directory of the env file that keeps the version can be
// written to: a file that is mounted by itself could not be replaced in one step.
func (c compose) mounts() []string {
	writable := path.Dir(c.envFiles[len(c.envFiles)-1])
	dirs := []string{path.Clean(c.dir)}

	for _, name := range slices.Concat(c.files, c.envFiles) {
		dirs = append(dirs, path.Dir(name))
	}

	slices.Sort(dirs)

	mounts, covered := []string{bind(writable, writable)}, []string{writable}

	for _, dir := range slices.Compact(dirs) {
		if !slices.ContainsFunc(covered, func(parent string) bool { return within(dir, parent) }) {
			mounts, covered = append(mounts, bind(dir, dir)+",readonly"), append(covered, dir)
		}
	}

	return mounts
}

func within(dir, parent string) bool { return dir == parent || strings.HasPrefix(dir, parent+"/") }

func splitList(raw string) []string {
	return slices.DeleteFunc(strings.Split(raw, ","), func(part string) bool { return part == "" })
}
