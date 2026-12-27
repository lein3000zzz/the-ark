// Package vault encrypts the secrets The Ark has to store and read back, and derives the
// keys it needs from ARK_SECRET_KEY.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	// KeySize is the size of every derived key, for AES-256 and HMAC-SHA256 alike.
	KeySize = 32

	// version starts every sealed value, so that another scheme can follow this one.
	version = "v1:"

	encryptionInfo = "the-ark/vault/v1/aes-256-gcm"

	minSecretSize = 32
)

// ErrOpen means a value cannot be decrypted: another key, another context, or changed since.
// Which of them it was cannot be told apart.
var ErrOpen = errors.New("cannot decrypt: wrong key, wrong context or damaged value")

// DeriveKey returns a key for one purpose, named by info. Keys for different purposes say
// nothing about each other or about the secret.
func DeriveKey(secret, info string) ([]byte, error) {
	if len(secret) < minSecretSize {
		return nil, fmt.Errorf("the secret must be at least %d characters", minSecretSize)
	}

	key, err := hkdf.Key(sha256.New, []byte(secret), nil, info, KeySize)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}

	return key, nil
}

// Vault encrypts with AES-256-GCM. It is safe for concurrent use.
type Vault struct {
	aead cipher.AEAD
}

// New returns a Vault whose key comes from the secret.
func New(secret string) (*Vault, error) {
	key, err := DeriveKey(secret, encryptionInfo)
	if err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}

	return &Vault{aead: aead}, nil
}

// Seal encrypts plaintext. The context, such as a setting's name, is not secret and not
// stored: Open needs the same one, so a value cannot be moved to another place.
func (v *Vault) Seal(plaintext, context string) (string, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("make nonce: %w", err)
	}

	sealed := v.aead.Seal(nonce, nonce, []byte(plaintext), []byte(context))

	return version + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open decrypts what Seal returned.
func (v *Vault) Open(sealed, context string) (string, error) {
	encoded, ok := strings.CutPrefix(sealed, version)
	if !ok {
		return "", ErrOpen
	}

	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) < v.aead.NonceSize() {
		return "", ErrOpen
	}

	nonce, ciphertext := raw[:v.aead.NonceSize()], raw[v.aead.NonceSize():]

	plaintext, err := v.aead.Open(nil, nonce, ciphertext, []byte(context))
	if err != nil {
		return "", ErrOpen
	}

	return string(plaintext), nil
}
