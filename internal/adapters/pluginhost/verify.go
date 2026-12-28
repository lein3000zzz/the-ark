package pluginhost

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxManifest  = 64 * 1024
	maxSignature = 4 * 1024

	signatureSuffix = ".minisig"
)

func refuse(status domain.ExternalStatus, format string, args ...any) error {
	return &domain.PluginStartError{Status: status, Reason: fmt.Sprintf(format, args...)}
}

// verify makes sure that a program is the one that is meant, and that someone who is trusted has signed it
// if there is anyone.
func (h *Host) verify(path, digest, signature string) error {
	file, err := os.Open(path)
	if err != nil {
		return refuse(domain.ExternalCrashed, "its program cannot be read")
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return refuse(domain.ExternalCrashed, "its program is not a file")
	}

	hash, prehash := sha256.New(), newPrehash()
	if _, err := io.Copy(io.MultiWriter(hash, prehash), file); err != nil {
		return refuse(domain.ExternalCrashed, "its program cannot be read")
	}

	found := hex.EncodeToString(hash.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(found), []byte(digest)) != 1 {
		return refuse(domain.ExternalChecksum, "its program is not the one that was installed: the SHA-256 is %s and must be %s", found, digest)
	}

	if len(h.keys) == 0 {
		return nil
	}

	if signature == "" {
		return refuse(domain.ExternalSignature, "it is not signed, which ARK_PLUGIN_TRUSTED_KEYS asks for")
	}

	if err := verifySignature(h.keys, signature, prehash.Sum(nil)); err != nil {
		return refuse(domain.ExternalSignature, "its signature does not count: %s", err)
	}

	return nil
}

// signatureBeside reads the signature in a file next to a program, if there is one.
func signatureBeside(dir, binary string) (string, error) {
	path, err := within(dir, filepath.FromSlash(binary)+signatureSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		return "", err
	}

	raw, err := readSmall(path, maxSignature)
	if err != nil {
		return "", err
	}

	text := strings.TrimSpace(string(raw))
	if !domain.ValidSignatureText(text) {
		return "", domain.Invalid("%s must be the text of a minisign signature", filepath.Base(path))
	}

	return text, nil
}

// readSmall reads a file that has no reason to be large.
func readSmall(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}

	// Reading anything else might wait for good.
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, domain.Invalid("%s is not a small file", filepath.Base(path))
	}

	raw, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}

	return raw, nil
}
