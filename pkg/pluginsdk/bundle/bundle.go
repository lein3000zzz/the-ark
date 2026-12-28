// Package bundle packs a plugin into the .tar.gz that The Ark installs.
package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

// ManifestName is the file in a bundle that says what is in it.
const ManifestName = "ark-plugin.json"

const (
	manifestMode = 0o644
	binaryMode   = 0o755
)

// Manifest is ark-plugin.json. It is read before the plugin runs for the first time.
type Manifest struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Version     string             `json:"version"`
	Description string             `json:"description"`
	Category    pluginsdk.Category `json:"category"`
	// Binary is the path of the program within the bundle.
	Binary string `json:"binary"`
	// SHA256 is its digest in hex. Write fills it in.
	SHA256 string `json:"sha256"`
	// Permissions are what the plugin has to be allowed to do before it runs.
	Permissions   []pluginsdk.Permission `json:"permissions"`
	MinArkVersion string                 `json:"min_ark_version,omitempty"`
	// Signature is the text of a minisign signature of the program.
	Signature string `json:"signature,omitempty"`
}

// ReadManifest reads an ark-plugin.json, and refuses fields that there are not.
func ReadManifest(raw []byte) (Manifest, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", ManifestName, err)
	}

	return manifest, nil
}

// Write packs a program and its manifest. The same input gives the same bytes every time.
func Write(out io.Writer, manifest Manifest, program []byte) error {
	if manifest.ID == "" {
		return errors.New("the manifest has no id")
	}

	if !fs.ValidPath(manifest.Binary) || manifest.Binary == "." || manifest.Binary == ManifestName {
		return fmt.Errorf("%q cannot be the path of the program", manifest.Binary)
	}

	digest := sha256.Sum256(program)
	manifest.SHA256 = hex.EncodeToString(digest[:])

	about, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the manifest: %w", err)
	}

	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)

	for _, file := range []struct {
		name    string
		mode    int64
		content []byte
	}{
		{ManifestName, manifestMode, append(about, '\n')},
		{manifest.Binary, binaryMode, program},
	} {
		if err := archive.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg, Name: file.name, Mode: file.mode, Size: int64(len(file.content)), ModTime: time.Unix(0, 0), Format: tar.FormatPAX,
		}); err != nil {
			return fmt.Errorf("pack %s: %w", file.name, err)
		}

		if _, err := archive.Write(file.content); err != nil {
			return fmt.Errorf("pack %s: %w", file.name, err)
		}
	}

	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		return fmt.Errorf("pack the plugin: %w", err)
	}

	return nil
}
