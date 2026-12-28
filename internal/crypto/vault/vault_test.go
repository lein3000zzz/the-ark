package vault_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
)

const (
	secret  = "0123456789abcdef0123456789abcdef"
	context = "mail.smtp/password"
)

func newVault(t *testing.T, secret string) *vault.Vault {
	t.Helper()

	v, err := vault.New(secret)
	require.NoError(t, err)

	return v
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	v := newVault(t, secret)

	for _, plaintext := range []string{"", "hunter2", strings.Repeat("ключ🔑", 500)} {
		sealed, err := v.Seal(plaintext, context)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(sealed, "v1:"))

		if plaintext != "" {
			assert.NotContains(t, sealed, plaintext)
		}

		// A vault made later from the same secret, as after a restart.
		opened, err := newVault(t, secret).Open(sealed, context)
		require.NoError(t, err)
		assert.Equal(t, plaintext, opened)
	}
}

func TestSealingTwiceDiffers(t *testing.T) {
	t.Parallel()

	v := newVault(t, secret)

	first, err := v.Seal("hunter2", context)
	require.NoError(t, err)

	second, err := v.Seal("hunter2", context)
	require.NoError(t, err)
	assert.NotEqual(t, first, second)
}

func TestWrongKeyFails(t *testing.T) {
	t.Parallel()

	sealed, err := newVault(t, secret).Seal("hunter2", context)
	require.NoError(t, err)

	_, err = newVault(t, secret+"x").Open(sealed, context)
	require.ErrorIs(t, err, vault.ErrOpen)
}

func TestWrongContextFails(t *testing.T) {
	t.Parallel()

	v := newVault(t, secret)

	sealed, err := v.Seal("hunter2", context)
	require.NoError(t, err)

	for _, other := range []string{"", "connector.proxmox/token", context + " "} {
		_, err = v.Open(sealed, other)
		require.ErrorIs(t, err, vault.ErrOpen)
	}
}

func TestTamperingFails(t *testing.T) {
	t.Parallel()

	v := newVault(t, secret)

	sealed, err := v.Seal("hunter2", context)
	require.NoError(t, err)

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, "v1:"))
	require.NoError(t, err)

	// Every byte counts: the nonce, the ciphertext and the tag.
	for i := range raw {
		changed := append([]byte(nil), raw...)
		changed[i] ^= 1

		_, err = v.Open("v1:"+base64.StdEncoding.EncodeToString(changed), context)
		require.ErrorIs(t, err, vault.ErrOpen, "byte %d", i)
	}

	for _, damaged := range []string{
		"", "v1:", "v1:not base64", "v1:AAAA", "hunter2",
		strings.TrimPrefix(sealed, "v1:"), "v2:" + strings.TrimPrefix(sealed, "v1:"), sealed[:len(sealed)-8],
	} {
		_, err = v.Open(damaged, context)
		require.ErrorIs(t, err, vault.ErrOpen, "%q", damaged)
	}
}

func TestDeriveKey(t *testing.T) {
	t.Parallel()

	first, err := vault.DeriveKey(secret, "one")
	require.NoError(t, err)
	assert.Len(t, first, vault.KeySize)

	again, err := vault.DeriveKey(secret, "one")
	require.NoError(t, err)
	assert.Equal(t, first, again)

	other, err := vault.DeriveKey(secret, "two")
	require.NoError(t, err)
	assert.NotEqual(t, first, other)

	_, err = vault.DeriveKey("short", "one")
	require.Error(t, err)

	_, err = vault.New("short")
	require.Error(t, err)
}
