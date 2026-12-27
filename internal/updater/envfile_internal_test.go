package updater

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
)

func TestVersionInEnvFile(t *testing.T) {
	t.Parallel()

	added := "# The version that the updater last updated to.\nARK_VERSION=2.0.0\n"

	for name, test := range map[string]struct {
		content string
		version string
		set     bool
		updated string
	}{
		"set":              {"A=1\nARK_VERSION=1.0.0\nB=2\n", "1.0.0", true, "A=1\nARK_VERSION=2.0.0\nB=2\n"},
		"single quotes":    {"ARK_VERSION='1.0.0' # pinned\n", "1.0.0", true, "ARK_VERSION=2.0.0\n"},
		"double quotes":    {`ARK_VERSION="1.0.0"`, "1.0.0", true, "ARK_VERSION=2.0.0"},
		"comment after it": {"ARK_VERSION=1.0.0 # pinned\n", "1.0.0", true, "ARK_VERSION=2.0.0\n"},
		"Windows lines":    {"A=1\r\n  ARK_VERSION = 1.0.0 \r\nB=2\r\n", "1.0.0", true, "A=1\r\nARK_VERSION=2.0.0\r\nB=2\r\n"},
		"exported":         {"export ARK_VERSION=latest\n", "latest", true, "export ARK_VERSION=2.0.0\n"},
		"twice":            {"ARK_VERSION=1\nARK_VERSION=2\n", "2", true, "ARK_VERSION=2.0.0\nARK_VERSION=2.0.0\n"},
		"empty value":      {"ARK_VERSION=\n", "", true, "ARK_VERSION=2.0.0\n"},
		"commented out":    {"# ARK_VERSION=1.0.0\n", "", false, "# ARK_VERSION=1.0.0\n\n" + added},
		"other names":      {"ARK_VERSIONS=1\nMY_ARK_VERSION=1\n", "", false, "ARK_VERSIONS=1\nMY_ARK_VERSION=1\n\n" + added},
		"no line break":    {"A=1", "", false, "A=1\n\n" + added},
		"empty file":       {"", "", false, added},
	} {
		version, ok := versionIn(test.content)
		assert.Equal(t, test.version, version, name)
		assert.Equal(t, test.set, ok, name)
		assert.Equal(t, test.updated, withVersion(test.content, "2.0.0"), name)
	}
}

func TestEnvFileIsReplacedInOneStep(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, link := filepath.Join(dir, "ark.env"), filepath.Join(dir, ".env")
	original := "SECRET=1\nARK_VERSION=1.0.0\n"

	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))
	require.NoError(t, os.Chmod(path, 0o640)) //nolint:gosec // G302: to see that it stays as it is.
	require.NoError(t, os.Symlink("ark.env", link))

	read := func() string {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		return string(raw)
	}

	file, err := openEnvFile(link)
	require.NoError(t, err)
	require.NoError(t, file.set("2.0.0"))
	assert.Equal(t, "SECRET=1\nARK_VERSION=2.0.0\n", read())

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link stays a link")

	info, err = os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())

	require.NoError(t, file.restore("1.0.0"))
	assert.Equal(t, original, read())

	// What somebody changed in the meantime is not lost.
	require.NoError(t, file.set("2.0.0"))
	require.NoError(t, os.WriteFile(path, []byte("SECRET=2\nARK_VERSION=2.0.0\n"), 0o600))
	require.NoError(t, file.restore("1.0.0"))
	assert.Equal(t, "SECRET=2\nARK_VERSION=1.0.0\n", read())

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "nothing is left behind")
}

func TestJournalKeepsTheEnd(t *testing.T) {
	t.Parallel()

	state := NewState(t.TempDir())
	record := &journal{state: state}

	for range maxLog {
		_, _ = record.Write([]byte("ä"))
	}

	_, _ = record.Write([]byte("x\x1b[31mred\x00\r\n\tdone"))
	record.change(func(status *protocol.Status) { status.State = "running" })
	require.NoError(t, record.failure)

	saved, err := state.Load()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(saved.LogTail), maxLog)
	assert.Contains(t, saved.LogTail, "äx[31mred\n\tdone")
	assert.NotContains(t, saved.LogTail, "\ufffd")
}

func TestDamagedStateIsIdle(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, content := range []string{"", "{", "[]", "{}"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, stateFile), []byte(content), 0o600))

		status, err := NewState(dir).Load()
		require.NoError(t, err)
		assert.Equal(t, "idle", status.State)
	}
}
