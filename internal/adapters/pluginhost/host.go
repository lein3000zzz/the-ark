// Package pluginhost runs plugins that are programs of their own. It unpacks them, makes sure that a
// program is the one that was installed, locks it in as far as the system can, and talks to it over gRPC.
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// DefaultMemoryMB is how much memory a plugin can use unless something else is set.
	DefaultMemoryMB = 256

	directoryMode = 0o750

	// What begins with this in the directory for plugins is not one: it is on its way in or out.
	stagingPrefix = ".staging-"
	oldName       = "old"
)

var _ ports.PluginHost = (*Host)(nil)

// Options is what a Host needs.
type Options struct {
	// Dir is where the plugins are, one directory for each. Without it there are none.
	Dir string
	// TrustedKeys are public keys of minisign. If there are any, only what they have signed runs.
	TrustedKeys []string
	// MemoryMB is how much memory each plugin can use, or 0 for the usual.
	MemoryMB int
	// Proxy is what plugins that may use the network are told to go through, or nil.
	Proxy *url.URL
	Log   logging.Logger
}

// Host runs the plugins in a directory.
type Host struct {
	dir      string
	keys     []publicKey
	memoryMB int
	proxy    *url.URL
	log      logging.Logger
	sandbox  bool

	// files is held while something in the directory is replaced.
	files sync.Mutex
}

// New returns a Host for a directory, which it makes if it is not there.
func New(ctx context.Context, opts Options) (*Host, error) {
	host := &Host{memoryMB: opts.MemoryMB, proxy: opts.Proxy, log: opts.Log.With("component", "plugins"), sandbox: sandboxAvailable()}

	if host.memoryMB == 0 {
		host.memoryMB = DefaultMemoryMB
	}

	for _, raw := range opts.TrustedKeys {
		key, err := parsePublicKey(raw)
		if err != nil {
			return nil, fmt.Errorf("read a trusted key: %w", err)
		}

		host.keys = append(host.keys, key)
	}

	if opts.Dir == "" {
		return host, nil
	}

	if err := os.MkdirAll(opts.Dir, directoryMode); err != nil {
		return nil, fmt.Errorf("make the directory for plugins: %w", err)
	}

	// Whatever is looked at later has to be below this, so it must not lead elsewhere itself.
	dir, err := filepath.EvalSymlinks(opts.Dir)
	if err == nil {
		dir, err = filepath.Abs(dir)
	}

	if err != nil {
		return nil, fmt.Errorf("find the directory for plugins: %w", err)
	}

	host.dir = dir

	if err := host.tidy(ctx); err != nil {
		return nil, err
	}

	// A program that is not locked in must not read the secrets out of the memory of this one.
	protectSelf()

	return host, nil
}

// tidy removes what an installation that was cut off has left.
func (h *Host) tidy(ctx context.Context) error {
	left, err := filepath.Glob(filepath.Join(h.dir, stagingPrefix+"*"))
	if err != nil {
		return fmt.Errorf("look for leftovers: %w", err)
	}

	for _, path := range left {
		if err := os.RemoveAll(path); err != nil {
			// They are in nobody's way.
			h.log.Warn(ctx, "cannot remove what is left of a plugin", "path", path, logging.Err(err))
		}
	}

	return nil
}

// Info says what can be done here.
func (h *Host) Info() domain.PluginHostInfo {
	return domain.PluginHostInfo{
		Configured: h.dir != "", Sandbox: h.sandbox, SignatureRequired: len(h.keys) > 0, MaxBundleSize: maxArchive,
	}
}

var errNoDirectory = domain.Invalid("there is no directory for plugins: set ARK_PLUGINS_DIR")

// Scan looks for plugins in the directory.
func (h *Host) Scan(ctx context.Context) ([]domain.PluginBundle, []domain.PluginProblem, error) {
	if h.dir == "" {
		return nil, nil, errNoDirectory
	}

	h.files.Lock()
	defer h.files.Unlock()

	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("read the directory for plugins: %w", err)
	}

	var (
		bundles  []domain.PluginBundle
		problems []domain.PluginProblem
	)

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		// Files beside the plugins, and what is hidden, such as lost+found is not.
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		bundle, err := h.inspect(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			// A directory without an ark-plugin.json is none of a plugin.
			continue
		}

		if err != nil {
			problems = append(problems, problemOf(entry.Name(), err))

			continue
		}

		bundles = append(bundles, bundle)
	}

	return bundles, problems, nil
}

func problemOf(id string, err error) domain.PluginProblem {
	problem := domain.PluginProblem{ID: domain.CleanReason(id), Status: domain.ExternalCrashed, Reason: domain.CleanReason(err.Error())}

	var start *domain.PluginStartError
	if errors.As(err, &start) {
		problem.Status = start.Status
	}

	return problem
}

// inspect reads the ark-plugin.json of a plugin and looks at its program. The error is os.ErrNotExist if
// there is no such file.
func (h *Host) inspect(id string) (domain.PluginBundle, error) {
	if !domain.ValidSlug(id) {
		return domain.PluginBundle{}, domain.Invalid("its directory must have the id of the plugin as its name")
	}

	bundle, err := h.read(filepath.Join(h.dir, id))
	if err != nil {
		return domain.PluginBundle{}, err
	}

	if bundle.ID != id {
		return domain.PluginBundle{}, domain.Invalid("it says that it is %q, but its directory is that of another plugin", bundle.ID)
	}

	return bundle, nil
}

// read is inspect for any directory.
func (h *Host) read(dir string) (domain.PluginBundle, error) {
	path, err := within(dir, domain.PluginBundleFile)
	if err != nil {
		return domain.PluginBundle{}, err
	}

	raw, err := readSmall(path, maxManifest)
	if err != nil {
		return domain.PluginBundle{}, err
	}

	bundle, err := domain.ParsePluginBundle(raw)
	if err != nil {
		return domain.PluginBundle{}, err
	}

	if bundle.Signature == "" {
		if bundle.Signature, err = signatureBeside(dir, bundle.Binary); err != nil {
			return domain.PluginBundle{}, err
		}
	}

	program, err := within(dir, filepath.FromSlash(bundle.Binary))
	if errors.Is(err, os.ErrNotExist) {
		return domain.PluginBundle{}, domain.Invalid("its program is missing")
	}

	if err != nil {
		return domain.PluginBundle{}, err
	}

	if err := h.verify(program, bundle.SHA256, bundle.Signature); err != nil {
		return domain.PluginBundle{}, err
	}

	return bundle, nil
}

// removed is the files of a plugin on their way out.
type removed struct {
	host *Host
	id   string
	// aside is where they are, or empty.
	aside string
}

// Remove takes the files of a plugin out of the way in one step, so that a part of it is never taken for a
// plugin.
func (h *Host) Remove(_ context.Context, id string) (ports.RemovedPlugin, error) {
	if h.dir == "" {
		return &removed{}, nil
	}

	if !domain.ValidSlug(id) {
		return nil, domain.ErrNotFound
	}

	h.files.Lock()
	defer h.files.Unlock()

	aside, err := h.aside(id)
	if err != nil {
		return nil, err
	}

	return &removed{host: h, id: id, aside: aside}, nil
}

func (r *removed) Rollback() error {
	if r.aside == "" {
		return nil
	}

	r.host.files.Lock()
	defer r.host.files.Unlock()

	from := r.aside
	// What cannot be put back is not deleted, as there is no other.
	r.aside = ""

	if err := os.Rename(filepath.Join(from, oldName), filepath.Join(r.host.dir, r.id)); err != nil {
		return fmt.Errorf("put the plugin back: %w", err)
	}

	return os.Remove(from)
}

func (r *removed) Discard() {
	if r.aside != "" {
		// If that fails they are in nobody's way, and the next start tries once more.
		_ = os.RemoveAll(r.aside)
	}
}

// aside renames the directory of a plugin, and returns its new path. It is empty if there was none. A link
// is moved itself, and not what it leads to.
func (h *Host) aside(id string) (string, error) {
	parent, err := os.MkdirTemp(h.dir, stagingPrefix)
	if err != nil {
		return "", fmt.Errorf("make room for the old files: %w", err)
	}

	aside := filepath.Join(parent, oldName)

	err = os.Rename(filepath.Join(h.dir, id), aside)
	if err == nil {
		return parent, nil
	}

	_ = os.Remove(parent)

	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	if errors.Is(err, os.ErrPermission) {
		return "", domain.Invalid("the files of %s belong to another user: give them to the one that The Ark runs as, which is 65532 in Docker", id)
	}

	return "", fmt.Errorf("move the old files: %w", err)
}

// within returns the real path of a file below a directory, and refuses one that leads out of it.
func within(dir, name string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("find the files of the plugin: %w", err)
	}

	path, err := filepath.EvalSymlinks(filepath.Join(root, name))
	if err != nil {
		return "", fmt.Errorf("find the files of the plugin: %w", err)
	}

	below, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(below) {
		return "", domain.Invalid("%s leads out of its directory", filepath.ToSlash(name))
	}

	return path, nil
}
