package pluginhost

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// maxArchive is how large an archive can be, and maxUnpacked what is in it.
	maxArchive  = 50 * 1024 * 1024
	maxUnpacked = 128 * 1024 * 1024
	maxFiles    = 1000
	maxNameSize = 255

	fileMode    = 0o640
	programMode = 0o750
)

var (
	errTooLarge   = domain.Invalid("the bundle has more than %d MiB", maxArchive/1024/1024)
	errUnpacked   = domain.Invalid("what is in the bundle has more than %d MiB", maxUnpacked/1024/1024)
	errNoArchive  = domain.Invalid("this is not a .tar.gz with a plugin in it")
	errOneProgram = domain.Invalid("there is no %s in the bundle", domain.PluginBundleFile)
)

// limited fails once more was read than there may be, which io.LimitReader takes for the end.
type limited struct {
	from io.Reader
	left int64
	err  error
}

func (l *limited) Read(into []byte) (int, error) {
	if l.left < 0 {
		return 0, l.err
	}

	// One more than there may be, to tell the end from too much.
	if int64(len(into)) > l.left+1 {
		into = into[:l.left+1]
	}

	read, err := l.from.Read(into)

	if l.left -= int64(read); l.left < 0 {
		return 0, l.err
	}

	return read, err
}

// staged is a plugin that was unpacked, but is not where it is started from.
type staged struct {
	host   *Host
	parent string
	dir    string
	bundle domain.PluginBundle
	// old is where the one that was replaced is until this is discarded, or empty.
	old string
}

// Unpack reads a .tar.gz and looks at what is in it.
func (h *Host) Unpack(ctx context.Context, archive io.Reader) (ports.StagedPlugin, error) {
	if h.dir == "" {
		return nil, errNoDirectory
	}

	// On the same file system as where it goes, so that it can be put there in one step.
	parent, err := os.MkdirTemp(h.dir, stagingPrefix)
	if err != nil {
		return nil, fmt.Errorf("make room for the plugin: %w", err)
	}

	plugin := &staged{host: h, parent: parent, dir: filepath.Join(parent, "new")}

	if err := plugin.fill(ctx, archive); err != nil {
		plugin.Discard()

		var start *domain.PluginStartError
		if errors.As(err, &start) {
			return nil, domain.Invalid("this is not installed: %s", start.Reason)
		}

		return nil, err
	}

	return plugin, nil
}

func (s *staged) fill(ctx context.Context, archive io.Reader) error {
	if err := os.Mkdir(s.dir, directoryMode); err != nil {
		return fmt.Errorf("make room for the plugin: %w", err)
	}

	if err := unpack(ctx, archive, s.dir); err != nil {
		return err
	}

	bundle, err := s.host.read(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return errOneProgram
	}

	if err != nil {
		return err
	}

	// Whatever the archive said, the program can be run, and nothing else.
	program, err := within(s.dir, filepath.FromSlash(bundle.Binary))
	if err != nil {
		return err
	}

	if err := os.Chmod(program, programMode); err != nil {
		return fmt.Errorf("make the program one: %w", err)
	}

	s.bundle = bundle

	return nil
}

// unpack writes the files and directories of an archive below a directory. Everything else in it, such as
// links, is refused, and so is a name that leads elsewhere.
func unpack(ctx context.Context, archive io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("make room for the plugin: %w", err)
	}
	defer func() { _ = root.Close() }()

	compressed, err := gzip.NewReader(&limited{from: archive, left: maxArchive, err: errTooLarge})
	if err != nil {
		return unreadable(err)
	}
	defer func() { _ = compressed.Close() }()

	// All that comes out counts, also what is no file.
	files := tar.NewReader(&limited{from: compressed, left: maxUnpacked, err: errUnpacked})
	// And so does what is written: a file with holes in it is longer than what there is of it in here.
	contents := &limited{from: files, left: maxUnpacked, err: errUnpacked}

	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return unreadable(err)
		}

		if count >= maxFiles {
			return domain.Invalid("there are more than %d files in the bundle", maxFiles)
		}

		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}

		name, err := safeName(header.Name)
		if err != nil {
			return err
		}

		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, directoryMode)
		case tar.TypeReg:
			err = writeFile(root, name, contents)
		default:
			return domain.Invalid("%s in the bundle is neither a file nor a directory", domain.CleanReason(name))
		}

		if err != nil {
			return err
		}
	}
}

// safeName returns a name in an archive as a path, and refuses one that is not plainly below the top.
func safeName(name string) (string, error) {
	cleaned := strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if cleaned == "" {
		cleaned = "."
	}

	if !fs.ValidPath(cleaned) || strings.ContainsAny(cleaned, "\\:\x00") || len(cleaned) > maxNameSize || !filepath.IsLocal(filepath.FromSlash(cleaned)) {
		return "", domain.Invalid("the bundle has a file whose name leads elsewhere: %s", domain.CleanReason(name))
	}

	return cleaned, nil
}

func writeFile(root *os.Root, name string, from io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), directoryMode); err != nil {
		return fmt.Errorf("unpack the plugin: %w", err)
	}

	// Two of the same name are refused, as nobody could tell which one counts.
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if errors.Is(err, os.ErrExist) {
		return domain.Invalid("%s is in the bundle twice", domain.CleanReason(name))
	}

	if err != nil {
		return fmt.Errorf("unpack the plugin: %w", err)
	}

	_, copied := io.Copy(file, from)
	closed := file.Close()

	if copied != nil {
		return unreadable(copied)
	}

	if closed != nil {
		return fmt.Errorf("unpack the plugin: %w", closed)
	}

	return nil
}

// unreadable is what to say of an archive that cannot be read to its end. A limit says so itself, and so
// does whoever sends it.
func unreadable(err error) error {
	var invalid *domain.InvalidError
	if errors.As(err, &invalid) {
		return invalid
	}

	var failed *fs.PathError
	if errors.As(err, &failed) {
		return fmt.Errorf("unpack the plugin: %w", err)
	}

	return errNoArchive
}

func (s *staged) Bundle() domain.PluginBundle { return s.bundle }

func (s *staged) Commit() error {
	s.host.files.Lock()
	defer s.host.files.Unlock()

	old, err := s.host.aside(s.bundle.ID)
	if err != nil {
		return err
	}

	s.old = old

	if err := os.Rename(s.dir, s.target()); err != nil {
		return errors.Join(fmt.Errorf("put the plugin in its place: %w", err), s.restore())
	}

	return nil
}

func (s *staged) target() string { return filepath.Join(s.host.dir, s.bundle.ID) }

func (s *staged) Rollback() error {
	s.host.files.Lock()
	defer s.host.files.Unlock()

	if err := os.Rename(s.target(), s.dir); err != nil {
		return fmt.Errorf("take the plugin back: %w", err)
	}

	return s.restore()
}

// restore puts the one that was there before back in its place.
func (s *staged) restore() error {
	if s.old == "" {
		return nil
	}

	if err := os.Rename(filepath.Join(s.old, oldName), s.target()); err != nil {
		// It is not deleted then, as it is the only one there is.
		s.old = ""

		return fmt.Errorf("put the old plugin back: %w", err)
	}

	return nil
}

func (s *staged) Discard() {
	_ = os.RemoveAll(s.parent)

	if s.old != "" {
		// If that fails it is of no use, and the next start tries once more.
		_ = os.RemoveAll(s.old)
	}
}
