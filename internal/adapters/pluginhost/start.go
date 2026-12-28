package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"github.com/hashicorp/go-plugin/runner"
	"google.golang.org/grpc"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

const (
	// startTimeout is how long a plugin may take until it listens. Someone waits for that.
	startTimeout = 10 * time.Second

	// endWithin is how long a plugin has to end by itself once it is asked to.
	endWithin = time.Second
	// lastWords is how long a plugin that does not work has to say why.
	lastWords = 500 * time.Millisecond

	scratchPrefix = "ark-plugin-"
	pluginPath    = "/usr/bin:/bin"

	maxStream = 1024 * 1024
)

// passedOn are the variables that go-plugin sets for the plugin and that it needs: which versions of the
// protocol there are, the certificate to trust, and where to listen.
var passedOn = []string{
	pluginsdk.Handshake.MagicCookieKey, "PLUGIN_PROTOCOL_VERSIONS", "PLUGIN_CLIENT_CERT", goplugin.EnvUnixSocketDir,
}

// running is a plugin that runs.
type running struct {
	id        string
	remote    ports.Plugin
	sandboxed bool

	client  *goplugin.Client
	process *process
	output  *output

	// stopping says that it is this side that ends it.
	stopping atomic.Bool
	done     chan struct{}
}

var _ ports.PluginRuntime = (*running)(nil)

// Start looks at a plugin once more and runs it.
func (h *Host) Start(ctx context.Context, plugin domain.InstalledPlugin, gone func()) (ports.PluginRuntime, error) {
	if h.dir == "" {
		return nil, errNoDirectory
	}

	if !h.sandbox && !plugin.AllowUnsandboxed {
		return nil, refuse(domain.ExternalStopped, "this system cannot lock a plugin in, and it is not allowed to run without that")
	}

	dir, program, err := h.locate(plugin)
	if err != nil {
		return nil, err
	}

	// The last thing before it runs.
	if err := h.verify(program, plugin.SHA256, plugin.Signature); err != nil {
		h.log.Warn(ctx, "a plugin is not started", "plugin", plugin.ID, "reason", err.Error())

		return nil, err
	}

	// Its own each time, so that nothing is left of the last time.
	scratch, err := os.MkdirTemp("", scratchPrefix)
	if err == nil {
		scratch, err = filepath.EvalSymlinks(scratch)
	}

	if err != nil {
		return nil, fmt.Errorf("make room for the plugin: %w", err)
	}

	started, err := h.run(ctx, plugin, order{
		Program: program, Dir: dir, Scratch: scratch, MemoryMB: h.memoryMB, Sandbox: h.sandbox, Network: mayConnect(plugin),
	}, gone)
	if err != nil {
		_ = os.RemoveAll(scratch)

		return nil, err
	}

	return started, nil
}

// locate returns the directory and the program of a plugin, both without any links in them.
func (h *Host) locate(plugin domain.InstalledPlugin) (dir, program string, err error) {
	binary, ok := strings.CutPrefix(plugin.BinaryPath, plugin.ID+"/")
	if !ok || !domain.ValidSlug(plugin.ID) {
		return "", "", refuse(domain.ExternalCrashed, "its program is not in its directory")
	}

	if dir, err = within(h.dir, plugin.ID); err == nil {
		program, err = within(dir, filepath.FromSlash(binary))
	}

	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", "", refuse(domain.ExternalCrashed, "its files are missing")
	case err != nil:
		return "", "", refuse(domain.ExternalCrashed, "its files cannot be used: %s", err)
	default:
		return dir, program, nil
	}
}

func mayConnect(plugin domain.InstalledPlugin) bool {
	return plugin.May(domain.PermissionNetworkOutbound) || plugin.May(domain.PermissionNetworkPrivate)
}

// environment is all that a plugin gets of one. Nothing of that of this process is in it.
func (h *Host) environment(plugin domain.InstalledPlugin, scratch string) []string {
	env := []string{"PATH=" + pluginPath, "TMPDIR=" + scratch}

	if h.proxy != nil && mayConnect(plugin) {
		env = append(env, "HTTP_PROXY="+h.proxy.String(), "HTTPS_PROXY="+h.proxy.String())
	}

	return env
}

func (h *Host) run(ctx context.Context, plugin domain.InstalledPlugin, order order, gone func()) (*running, error) {
	cmd, err := command(order)
	if err != nil {
		return nil, err
	}

	cmd.Dir, cmd.Env = order.Scratch, h.environment(plugin, order.Scratch)

	process, err := newProcess(cmd, order.Program, order.Scratch)
	if err != nil {
		return nil, err
	}

	r := &running{
		id: plugin.ID, sandboxed: order.Sandbox, process: process, done: make(chan struct{}),
		output: &output{log: h.log.With("plugin", plugin.ID)},
	}
	r.client = goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  pluginsdk.Handshake,
		Plugins:          pluginsdk.Plugins(),
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		StartTimeout:     startTimeout,
		// Only the one that has started it can talk to it, whoever else finds the socket.
		AutoMTLS:    true,
		SkipHostEnv: true,
		// What it can have this process read at once. Those that call the plugin have a limit of their own.
		GRPCDialOptions:  []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxStream))},
		UnixSocketConfig: &goplugin.UnixSocketConfig{TempDir: order.Scratch},
		Stderr:           r.output,
		SyncStderr:       r.output,
		Logger:           hclog.NewNullLogger(),
		RunnerFunc: func(_ hclog.Logger, wanted *exec.Cmd, _ string) (runner.Runner, error) {
			for _, variable := range wanted.Env {
				if name, _, _ := strings.Cut(variable, "="); slices.Contains(passedOn, name) {
					cmd.Env = append(cmd.Env, variable)
				}
			}

			return process, nil
		},
	})

	begun := time.Now()

	if err := r.begin(ctx, plugin); err != nil {
		r.discard(ctx)

		return nil, err
	}

	h.log.Info(ctx, "a plugin runs", "plugin", plugin.ID, "version", plugin.Version, "pid", process.ID(), "sandboxed", r.sandboxed,
		"took", time.Since(begun).Round(time.Millisecond).String())

	go func() {
		<-process.ended

		gone()
		r.clean(context.WithoutCancel(ctx))
		close(r.done)
	}()

	return r, nil
}

// begin starts the program and asks it who it is.
func (r *running) begin(ctx context.Context, plugin domain.InstalledPlugin) error {
	started := make(chan error, 1)

	go func() {
		// The program ends with the thread that has started it, so this one stays for as long.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		_, err := r.client.Start()
		started <- err

		if err == nil {
			<-r.process.ended
		}
	}()

	select {
	case err := <-started:
		if err != nil {
			return r.broken(ctx, err)
		}
	case <-ctx.Done():
		_ = r.process.Kill(context.WithoutCancel(ctx))

		return errors.Join(ctx.Err(), <-started)
	}

	// It listens by now, which does not mean that it answers.
	connecting, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	unlink := context.AfterFunc(connecting, func() { _ = r.process.Kill(context.WithoutCancel(ctx)) })
	defer unlink()

	protocol, err := r.client.Client()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err != nil {
		return r.broken(ctx, err)
	}

	client, err := pluginsdk.Dispense(protocol)
	if err != nil {
		return r.broken(ctx, err)
	}

	r.remote, err = newRemote(ctx, client, plugin, r)

	return err
}

// broken is why a plugin did not start. What it said itself says more than what became of the connection.
func (r *running) broken(ctx context.Context, err error) error {
	// It may still be about to say it.
	select {
	case <-r.process.ended:
	case <-time.After(lastWords):
	}

	r.discard(ctx)

	reason := err.Error()

	// The rest of it is for whoever writes plugins, and is in the log.
	reason, _, _ = strings.Cut(reason, "\n")

	if said := r.output.excerpt(); said != "" {
		reason = said
	}

	return refuse(domain.ExternalCrashed, "it does not start: %s", domain.CleanReason(reason))
}

// discard ends a plugin that did not get far enough to be used.
func (r *running) discard(ctx context.Context) {
	r.stopping.Store(true)
	_ = r.process.Kill(context.WithoutCancel(ctx))
	r.client.Kill()
}

// clean closes the connection to a plugin that has ended, and deletes what it has written.
func (r *running) clean(ctx context.Context) {
	// Whatever got away from it can still have its output open, which this ends.
	_ = r.process.Kill(ctx)
	r.client.Kill()

	_ = os.RemoveAll(r.process.scratch)
}

func (r *running) Plugin() ports.Plugin { return r.remote }

func (r *running) Sandboxed() bool { return r.sandboxed }

func (r *running) Done() <-chan struct{} { return r.done }

func (r *running) Err() error {
	if r.stopping.Load() {
		return nil
	}

	if said := r.output.excerpt(); said != "" {
		return refuse(domain.ExternalCrashed, "it has ended: %s", said)
	}

	return refuse(domain.ExternalCrashed, "it has ended without a reason")
}

// Stop asks the plugin to end, and makes it if it does not.
func (r *running) Stop() {
	r.stopping.Store(true)

	// The library waits for an answer for as long as the program runs, which is up to the program.
	force := time.AfterFunc(endWithin, func() { _ = r.process.Kill(context.Background()) })
	defer force.Stop()

	r.client.Kill()
	_ = r.process.Kill(context.Background())

	<-r.done
}
