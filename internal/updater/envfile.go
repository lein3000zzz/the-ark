package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	// versionVariable is what the Compose file takes the version of the images from.
	versionVariable = "ARK_VERSION"
	// defaultVersion is what the Compose file says without it.
	defaultVersion = "latest"

	versionComment = "# The version that the updater last updated to.\n"
)

// assignment returns what a line of an env file sets versionVariable to, if it does.
func assignment(line string) (value string, ok bool) {
	line = strings.TrimSpace(line)
	if rest, found := strings.CutPrefix(line, "export "); found {
		line = strings.TrimSpace(rest)
	}

	name, value, ok := strings.Cut(line, "=")
	if !ok || strings.TrimSpace(name) != versionVariable {
		return "", false
	}

	value = strings.TrimSpace(value)

	if value != "" && (value[0] == '\'' || value[0] == '"') {
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			return value[1 : end+1], true
		}
	}

	if comment := strings.Index(value, " #"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}

	return value, true
}

// versionIn returns the version an env file sets. The last line that does counts.
func versionIn(content string) (version string, ok bool) {
	for line := range strings.Lines(content) {
		if value, found := assignment(line); found {
			version, ok = value, true
		}
	}

	return version, ok
}

// withVersion returns an env file that sets the version, with everything else as it was.
func withVersion(content, version string) string {
	var (
		out strings.Builder
		set bool
	)

	for line := range strings.Lines(content) {
		if _, found := assignment(line); !found {
			out.WriteString(line)

			continue
		}

		if strings.HasPrefix(strings.TrimSpace(line), "export ") {
			out.WriteString("export ")
		}

		out.WriteString(versionVariable + "=" + version + line[len(strings.TrimRight(line, "\r\n")):])

		set = true
	}

	if set {
		return out.String()
	}

	if content != "" && !strings.HasSuffix(content, "\n") {
		out.WriteByte('\n')
	}

	if content != "" {
		out.WriteByte('\n')
	}

	out.WriteString(versionComment + versionVariable + "=" + version + "\n")

	return out.String()
}

// envFile is the env file that keeps the version, and how it was before the update.
type envFile struct {
	path     string
	original string
	written  string
}

func openEnvFile(path string) (*envFile, error) {
	// A link stays one: what it leads to is replaced.
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fmt.Errorf("find the env file: %w", err)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("read the env file: %w", err)
	}

	return &envFile{path: target, original: string(raw)}, nil
}

// set writes the version into the file.
func (f *envFile) set(version string) error {
	f.written = withVersion(f.original, version)

	return replaceFile(f.path, f.written)
}

// restore makes it say the version that ran before. What somebody else has changed since stays.
func (f *envFile) restore(previous string) error {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return fmt.Errorf("read the env file: %w", err)
	}

	said, ok := versionIn(f.original)
	if !ok || said == "" {
		said = defaultVersion
	}

	// It may have said something else than what ran.
	if string(raw) == f.written && said == previous {
		return replaceFile(f.path, f.original)
	}

	return replaceFile(f.path, withVersion(string(raw), previous))
}

// replaceFile puts new content in place of a file in one step: whoever reads it gets the old or
// the new, also after a crash. The owner and the permissions stay.
func replaceFile(path, content string) (err error) {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}

	temporary, err := writeBeside(path, content, func(file *os.File) error {
		owner, ok := info.Sys().(*syscall.Stat_t)
		if ok && (int(owner.Uid) != os.Geteuid() || int(owner.Gid) != os.Getegid()) {
			if err := file.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
				return err
			}
		}

		return file.Chmod(info.Mode().Perm())
	})
	if err != nil {
		return err
	}

	if err := os.Rename(temporary, path); err != nil {
		return errors.Join(fmt.Errorf("replace %s: %w", path, err), os.Remove(temporary))
	}

	return nil
}

// writeBeside writes a temporary file into the directory of path, all the way to the disk.
func writeBeside(path, content string, prepare func(*os.File) error) (name string, err error) {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return "", fmt.Errorf("write beside %s: %w", path, err)
	}

	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("write beside %s: %w", path, err), os.Remove(file.Name()))
		}
	}()

	_, err = file.WriteString(content)
	if err == nil && prepare != nil {
		err = prepare(file)
	}

	if err == nil {
		err = file.Sync()
	}

	return file.Name(), errors.Join(err, file.Close())
}
