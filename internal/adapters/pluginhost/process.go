package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-plugin/runner"
)

// drainTime is how long to go on reading what a plugin has written once it was ended. After that, only
// something that got away from it can still have its output open.
const drainTime = time.Second

var _ runner.Runner = (*process)(nil)

// process is the program of a plugin, as go-plugin wants to have it.
type process struct {
	cmd     *exec.Cmd
	program string
	scratch string

	stdout, stderr io.ReadCloser

	// ended is closed once it has.
	ended chan struct{}
	over  func()

	mu      sync.Mutex
	pid     int
	refused bool
	waited  bool
}

func newProcess(cmd *exec.Cmd, program, scratch string) (*process, error) {
	p := &process{cmd: cmd, program: program, scratch: scratch, ended: make(chan struct{})}
	p.over = sync.OnceFunc(func() { close(p.ended) })

	ofItsOwn(cmd)

	var err error
	if p.stdout, err = cmd.StdoutPipe(); err == nil {
		p.stderr, err = cmd.StderrPipe()
	}

	if err != nil {
		return nil, fmt.Errorf("read what the plugin says: %w", err)
	}

	return p, nil
}

var errCutOff = errors.New("it was stopped before it had started")

// Start runs the program. It ends along with the thread that this is called on.
func (p *process) Start(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.refused {
		return errCutOff
	}

	if err := p.cmd.Start(); err != nil {
		p.over()

		return err
	}

	p.pid = p.cmd.Process.Pid
	p.watch()

	return nil
}

// Wait is called by go-plugin once the output of the program was read to its end.
func (p *process) Wait(context.Context) error {
	// So that its number is not given to another before the last in its group is gone.
	<-p.finished()

	p.mu.Lock()
	p.waited = true
	p.mu.Unlock()

	err := p.cmd.Wait()
	p.over()

	return err
}

// Kill ends the program and everything that it has started, or keeps it from starting.
func (p *process) Kill(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.refused = true

	if p.pid == 0 {
		return nil
	}

	// Once it was waited for, its number may be that of another.
	if !p.waited {
		killGroup(p.pid)
	}

	time.AfterFunc(drainTime, func() {
		_ = p.stdout.Close()
		_ = p.stderr.Close()
	})

	return nil
}

func (p *process) Stdout() io.ReadCloser { return p.stdout }

func (p *process) Stderr() io.ReadCloser { return p.stderr }

func (p *process) Name() string { return filepath.Base(p.program) }

func (p *process) ID() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return strconv.Itoa(p.pid)
}

func (p *process) Diagnose(context.Context) string {
	return "Is it a plugin, and built for this system?"
}

// PluginToHost looks at where the plugin says that it listens. Anything but its own socket would have this
// server connect to whatever the plugin likes.
func (p *process) PluginToHost(network, address string) (hostNetwork, hostAddress string, err error) {
	if network != "unix" || !strings.HasPrefix(filepath.Clean(address), p.scratch+string(filepath.Separator)) {
		return "", "", errors.New("it does not listen where it should")
	}

	// A plugin that is not locked in can make links.
	resolved, err := filepath.EvalSymlinks(address)
	if err != nil || !strings.HasPrefix(resolved, p.scratch+string(filepath.Separator)) {
		return "", "", errors.New("it does not listen where it should")
	}

	return network, resolved, nil
}

// HostToPlugin is for calls in the other direction, of which there are none.
func (*process) HostToPlugin(network, address string) (pluginNetwork, pluginAddress string, err error) {
	return network, address, nil
}
