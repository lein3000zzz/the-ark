package pluginhost

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

type object = map[string]any

// about is an ark-plugin.json for a program.
func about(id, program string, more object) string {
	digest := sha256.Sum256([]byte(program))
	manifest := object{
		"id": id, "name": "Weather", "version": "1.0.0", "category": "connector", "binary": "weather", "sha256": hex.EncodeToString(digest[:]),
		"permissions": []string{"network:outbound"},
	}

	for name, value := range more {
		manifest[name] = value
	}

	raw, _ := json.Marshal(manifest) //nolint:errchkjson // Test data.

	return string(raw)
}

type entry struct {
	header  tar.Header
	content string
}

func file(name, content string) entry {
	return entry{tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}, content}
}

func packed(t *testing.T, entries ...entry) io.Reader {
	t.Helper()

	var out bytes.Buffer

	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)

	for _, one := range entries {
		one.header.Size = int64(len(one.content))
		require.NoError(t, archive.WriteHeader(&one.header))
		_, err := io.WriteString(archive, one.content)
		require.NoError(t, err)
	}

	require.NoError(t, archive.Close())
	require.NoError(t, compressed.Close())

	return &out
}

func newHost(t *testing.T, keys ...string) *Host {
	t.Helper()

	// One directory further down, so that a test sees what gets out.
	host, err := New(t.Context(), Options{Dir: filepath.Join(t.TempDir(), "plugins"), TrustedKeys: keys, Log: logging.Noop()})
	require.NoError(t, err)

	return host
}

// filesBelow lists everything below a directory.
func filesBelow(t *testing.T, dir string) []string {
	t.Helper()

	found := []string{}

	require.NoError(t, filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if path != dir {
			below, _ := filepath.Rel(dir, path)
			found = append(found, filepath.ToSlash(below))
		}

		return err
	}))

	return found
}

func TestUnpack(t *testing.T) {
	t.Parallel()

	host := newHost(t)
	program := "#!/bin/sh"

	install := func(more object) {
		staged, err := host.Unpack(t.Context(), packed(t,
			entry{header: tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o777}}, file("./ark-plugin.json", about("weather", program, more)),
			file("weather", program), file("docs/README.md", "hello"),
		))
		require.NoError(t, err)
		assert.Equal(t, "weather", staged.Bundle().ID)
		require.NoError(t, staged.Commit())
		staged.Discard()
	}

	install(nil)
	assert.Equal(t, []string{"weather", "weather/ark-plugin.json", "weather/docs", "weather/docs/README.md", "weather/weather"}, filesBelow(t, host.dir))

	info, err := os.Stat(filepath.Join(host.dir, "weather", "weather"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(programMode), info.Mode())

	info, err = os.Stat(filepath.Join(host.dir, "weather", "docs", "README.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(fileMode), info.Mode(), "whatever the archive says")

	// The next one takes its place, and nothing of the old one is left.
	require.NoError(t, os.WriteFile(filepath.Join(host.dir, "weather", "old"), nil, 0o600))
	install(object{"version": "2.0.0"})
	assert.NotContains(t, filesBelow(t, host.dir), "weather/old")

	bundles, problems, err := host.Scan(t.Context())
	require.NoError(t, err)
	assert.Empty(t, problems)
	require.Len(t, bundles, 1)
	assert.Equal(t, "2.0.0", bundles[0].Version)

	// Both ways back, for when it cannot be stored.
	staged, err := host.Unpack(t.Context(), packed(t, file("ark-plugin.json", about("weather", program, object{"version": "3.0.0"})), file("weather", program)))
	require.NoError(t, err)
	require.NoError(t, staged.Commit())
	assert.NoFileExists(t, filepath.Join(host.dir, "weather", "docs", "README.md"))
	require.NoError(t, staged.Rollback())
	staged.Discard()
	assert.FileExists(t, filepath.Join(host.dir, "weather", "docs", "README.md"))

	files, err := host.Remove(t.Context(), "weather")
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(host.dir, "weather"))
	require.NoError(t, files.Rollback())
	files.Discard()
	assert.FileExists(t, filepath.Join(host.dir, "weather", "weather"))

	for range 2 {
		files, err = host.Remove(t.Context(), "weather")
		require.NoError(t, err, "also if it is gone already")
		files.Discard()
	}

	_, err = host.Remove(t.Context(), "../plugins")
	require.Error(t, err)
	assert.Empty(t, filesBelow(t, host.dir))
}

func TestUnpackRefuses(t *testing.T) {
	t.Parallel()

	const program = "a program"

	plugin := file("ark-plugin.json", about("weather", program, nil))
	link := func(kind byte, name, to string) entry {
		return entry{header: tar.Header{Typeflag: kind, Name: name, Linkname: to}}
	}

	for name, test := range map[string]struct {
		entries []entry
		says    string
	}{
		"a name that leads up":                {[]entry{plugin, file("../escaped", "x")}, "leads elsewhere"},
		"a name that leads up later":          {[]entry{plugin, file("docs/../../escaped", "x")}, "leads elsewhere"},
		"an absolute name":                    {[]entry{plugin, file("/tmp/escaped", "x")}, "leads elsewhere"},
		"a name for another system":           {[]entry{plugin, file(`..\escaped`, "x")}, "leads elsewhere"},
		"a directory above":                   {[]entry{plugin, {header: tar.Header{Typeflag: tar.TypeDir, Name: "../escaped/"}}}, "leads elsewhere"},
		"a symbolic link":                     {[]entry{plugin, link(tar.TypeSymlink, "weather", "/bin/sh")}, "neither a file nor a directory"},
		"a symbolic link to write through":    {[]entry{link(tar.TypeSymlink, "out", "../.."), file("out/escaped", "x")}, "neither a file nor a directory"},
		"a hard link":                         {[]entry{plugin, link(tar.TypeLink, "weather", "/etc/passwd")}, "neither a file nor a directory"},
		"a device":                            {[]entry{plugin, {header: tar.Header{Typeflag: tar.TypeChar, Name: "weather"}}}, "neither a file nor a directory"},
		"a pipe":                              {[]entry{plugin, {header: tar.Header{Typeflag: tar.TypeFifo, Name: "weather"}}}, "neither a file nor a directory"},
		"a file twice":                        {[]entry{plugin, file("weather", program), file("weather", "another")}, "twice"},
		"nothing":                             {nil, "no ark-plugin.json"},
		"no ark-plugin.json":                  {[]entry{file("weather", program)}, "no ark-plugin.json"},
		"no program":                          {[]entry{plugin}, "missing"},
		"another program":                     {[]entry{plugin, file("weather", "another")}, "SHA-256"},
		"a program elsewhere":                 {[]entry{file("ark-plugin.json", about("weather", program, object{"binary": "../weather"}))}, "path of a file within"},
		"a program with an absolute path":     {[]entry{file("ark-plugin.json", about("weather", program, object{"binary": "/bin/sh"}))}, "path of a file within"},
		"an id that is a path":                {[]entry{file("ark-plugin.json", about("../x", program, nil)), file("weather", program)}, "the id"},
		"an id that is taken":                 {[]entry{file("ark-plugin.json", about("external", program, nil)), file("weather", program)}, "taken"},
		"a permission nobody knows":           {[]entry{file("ark-plugin.json", about("weather", program, object{"permissions": []string{"root"}})), file("weather", program)}, "permission"},
		"an ark-plugin.json that is too long": {[]entry{file("ark-plugin.json", about("weather", program, object{"x": string(make([]byte, maxManifest))}))}, "small file"},
		"more files than there can be": {func() []entry {
			many := make([]entry, maxFiles+1)
			for i := range many {
				many[i] = entry{header: tar.Header{Typeflag: tar.TypeDir, Name: "x"}}
			}

			return many
		}(), "more than 1000 files"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			host := newHost(t)

			staged, err := host.Unpack(t.Context(), packed(t, test.entries...))
			require.ErrorContains(t, err, test.says)
			assert.Nil(t, staged)

			var invalid *domain.InvalidError
			require.ErrorAs(t, err, &invalid, "it is the bundle that is wrong")
			assert.Equal(t, []string{"plugins"}, filesBelow(t, filepath.Dir(host.dir)), "nothing is left, and nothing got out")
		})
	}
}

// endless is an archive with one file that does not end.
func endless(t *testing.T, content io.Reader, size int64) io.Reader {
	t.Helper()

	reader, writer := io.Pipe()

	go func() {
		compressed := gzip.NewWriter(writer)
		archive := tar.NewWriter(compressed)

		err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "weather", Size: size})
		if err == nil {
			_, err = io.CopyN(archive, content, size)
		}

		if err == nil {
			err = compressed.Close()
		}

		_ = writer.CloseWithError(err)
	}()

	t.Cleanup(func() { _ = reader.Close() })

	return reader
}

// hollow is an archive with a file that is one large hole, which takes no room in here.
func hollow(t *testing.T, size int64) io.Reader {
	t.Helper()

	var out bytes.Buffer

	compressed := gzip.NewWriter(&out)
	block := func(name string, kind byte, content string) {
		header := make([]byte, 512)
		copy(header, name)
		copy(header[100:], "0000644\x000000000\x000000000\x00")
		copy(header[124:], fmt.Sprintf("%011o\x0000000000000\x00        ", len(content)))
		header[156] = kind
		copy(header[257:], "ustar\x0000")

		sum := 0
		for _, one := range header {
			sum += int(one)
		}

		copy(header[148:], fmt.Sprintf("%06o\x00 ", sum))

		_, err := compressed.Write(append(header, append([]byte(content), make([]byte, (512-len(content)%512)%512)...)...))
		require.NoError(t, err)
	}
	record := func(name, value string) string {
		length := len(name) + len(value) + 3
		length += len(strconv.Itoa(length + len(strconv.Itoa(length))))

		return fmt.Sprintf("%d %s=%s\n", length, name, value)
	}

	block("pax", tar.TypeXHeader, record("GNU.sparse.size", strconv.FormatInt(size, 10))+record("GNU.sparse.numblocks", "1")+
		record("GNU.sparse.map", strconv.FormatInt(size, 10)+",0"))
	block("weather", tar.TypeReg, "")

	_, err := compressed.Write(make([]byte, 1024))
	require.NoError(t, err)
	require.NoError(t, compressed.Close())

	return &out
}

type zeros struct{}

func (zeros) Read(into []byte) (int, error) {
	clear(into)

	return len(into), nil
}

func TestUnpackStops(t *testing.T) {
	t.Parallel()

	host := newHost(t)

	_, err := host.Unpack(t.Context(), endless(t, zeros{}, maxUnpacked*8))
	require.ErrorIs(t, err, errUnpacked, "a small archive with a lot in it")

	_, err = host.Unpack(t.Context(), hollow(t, maxUnpacked*8))
	require.ErrorIs(t, err, errUnpacked, "an archive with less in it than comes out")

	_, err = host.Unpack(t.Context(), endless(t, rand.Reader, maxArchive*2))
	require.ErrorIs(t, err, errTooLarge)

	for _, broken := range []string{"", "x", "\x1f\x8b\x08\x00 broken"} {
		_, err = host.Unpack(t.Context(), bytes.NewReader([]byte(broken)))
		require.ErrorIs(t, err, errNoArchive)
	}

	whole, err := io.ReadAll(packed(t, file("ark-plugin.json", about("weather", "x", nil)), file("weather", "x")))
	require.NoError(t, err)

	_, err = host.Unpack(t.Context(), bytes.NewReader(whole[:len(whole)/2]))
	require.ErrorIs(t, err, errNoArchive)
	assert.Empty(t, filesBelow(t, host.dir))

	nowhere, err := New(t.Context(), Options{Log: logging.Noop()})
	require.NoError(t, err)
	assert.False(t, nowhere.Info().Configured)

	_, err = nowhere.Unpack(t.Context(), bytes.NewReader(whole))
	require.ErrorContains(t, err, "ARK_PLUGINS_DIR")
}

func TestSignaturesAreAskedFor(t *testing.T) {
	t.Parallel()

	host := newHost(t, keyA)
	assert.True(t, host.Info().SignatureRequired)

	unpack := func(entries ...entry) error {
		staged, err := host.Unpack(t.Context(), packed(t, entries...))
		if err == nil {
			assert.NotEmpty(t, staged.Bundle().Signature)
			staged.Discard()
		}

		return err
	}
	signed := func(signature string) entry {
		return file("ark-plugin.json", about("weather", signedProgram, object{"signature": signature}))
	}

	require.NoError(t, unpack(signed(signedByA), file("weather", signedProgram)))
	require.NoError(t, unpack(signed(""), file("weather", signedProgram), file("weather.minisig", signedByA)), "in a file of its own")
	require.ErrorContains(t, unpack(signed(""), file("weather", signedProgram), file("weather.minisig", "a\x00\xff")), "text of a minisign")
	require.ErrorContains(t, unpack(signed(""), file("weather", signedProgram)), "not signed")
	require.ErrorContains(t, unpack(signed(signedByB), file("weather", signedProgram)), "not among the trusted")
	require.ErrorContains(t, unpack(signed("x"), file("weather", signedProgram)), "not one of minisign")

	_, err := New(t.Context(), Options{TrustedKeys: []string{"x"}, Log: logging.Noop()})
	require.Error(t, err)
}

func TestScan(t *testing.T) {
	t.Parallel()

	host := newHost(t)
	write := func(name, content string) {
		path := filepath.Join(host.dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	outside := filepath.Join(filepath.Dir(host.dir), "outside")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))

	write("good/ark-plugin.json", about("good", "x", nil))
	write("good/weather", "x")
	write("changed/ark-plugin.json", about("changed", "x", nil))
	write("changed/weather", "y")
	write("other/ark-plugin.json", about("good", "x", nil))
	write("other/weather", "x")
	write("escapes/ark-plugin.json", about("escapes", "x", nil))
	require.NoError(t, os.Symlink(outside, filepath.Join(host.dir, "escapes", "weather")))
	write("Bad Name/ark-plugin.json", "{}")
	write("not-one/readme", "x")
	write(".hidden/ark-plugin.json", "{}")
	write("a-file", "x")
	require.NoError(t, os.Symlink(filepath.Join(host.dir, "good"), filepath.Join(host.dir, "link")))

	bundles, problems, err := host.Scan(t.Context())
	require.NoError(t, err)
	require.Len(t, bundles, 1)
	assert.Equal(t, "good", bundles[0].ID)

	says := map[string]domain.PluginProblem{}
	for _, problem := range problems {
		says[problem.ID] = problem
	}

	require.Len(t, says, 4)
	assert.Equal(t, domain.ExternalChecksum, says["changed"].Status)
	assert.Contains(t, says["other"].Reason, "directory is that of another plugin")
	assert.Contains(t, says["escapes"].Reason, "leads out")
	assert.Contains(t, says["Bad Name"].Reason, "id of the plugin")

	// What an installation that was cut off has left is removed with the next start.
	write(stagingPrefix+"1/new/weather", "x")

	_, err = New(t.Context(), Options{Dir: host.dir, Log: logging.Noop()})
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(host.dir, stagingPrefix+"1"))
	assert.DirExists(t, filepath.Join(host.dir, "good"))
}
