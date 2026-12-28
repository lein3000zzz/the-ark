package pluginhost

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These were made with minisign 0.12, and not with anything in here.
const (
	signedProgram = "not really a program\n"

	keyA = "RWS24+yEGQvy7Amr75g/JC9m1VjKoKJufgAyq694YzpjuVSXFsN3HTzq"
	keyB = "RWQGYfAQldxXcnRxajxg1t5WTx4wT8sDMj0rtzSg6qt0llaNuZ76Uwz9"

	signedByA = `untrusted comment: signature from minisign secret key
RUS24+yEGQvy7B0v47KOrcUZUKwe1/JJhHrV7j9UT5PzeuJkxsDs0SkjzVO/bnw8HsFg3yXfDyfKGysXEHuEByL88UlCJ1/FZAs=
trusted comment: http-json 1.0.0
8jnRv622HvXer2S25hFfcOk35OmYQ/Kn8TQZDFUZKtNwSaDYrevZZEyxrwTXnPv+ebpqaxDqjGoL400UxeBVCg==
`
	signedByB = `untrusted comment: signature from minisign secret key
RUQGYfAQldxXcg11dnneRCaveAQnW34QzEV99972i5PjtFTiSFXsfTRmgchA4eHb0NkDV4MQSnNcYhZAi1gfIbPTkNjQJl8sWwk=
trusted comment: from b
lIKt6QzvUxse3vvdD5WvGGKJnnSGmw/X6HyMN9nGMn6vKfAxVnKmFcE7hT0YIqAqnX1lSiSCsCNtyMjAO8bGCA==
`
	signedTheOldWay = `untrusted comment: signature from minisign secret key
RWS24+yEGQvy7PGn9c5daiIUwjzedd06REtXa4ZS/6iQ80dYS3DE3o8fa2WYvrzUi7oYo3RvkP0P2Wyhd/xDg6LpK7wRea2LZAY=
trusted comment: old
kG2tFNJK8xtjG+Vn5sb1RDrNGimvkFtJbMYH58cWpSKnjSKzRy4kD/iNaFhnFDQ/kZcheU2OXoE8iDxhmlGOBg==
`
)

func prehashOf(content string) []byte {
	prehash := newPrehash()
	_, _ = prehash.Write([]byte(content))

	return prehash.Sum(nil)
}

func keysOf(t *testing.T, raw ...string) []publicKey {
	t.Helper()

	keys := make([]publicKey, len(raw))

	for i, one := range raw {
		var err error
		keys[i], err = parsePublicKey(one)
		require.NoError(t, err)
	}

	return keys
}

func TestMinisign(t *testing.T) {
	t.Parallel()

	both, program := keysOf(t, keyA, keyB), prehashOf(signedProgram)
	assert.Equal(t, "ECF20B1984ECE3B6", both[0].String(), "as minisign calls it")

	require.NoError(t, verifySignature(both, signedByA, program))
	require.NoError(t, verifySignature(both, signedByB, program))
	require.NoError(t, verifySignature(both, strings.ReplaceAll(signedByA, "\n", "\r\n"), program))

	// Every line but the first counts.
	line := func(number int, change func(string) string) string {
		lines := strings.Split(signedByA, "\n")
		lines[number] = change(lines[number])

		return strings.Join(lines, "\n")
	}
	flip := func(at int) func(string) string {
		return func(encoded string) string {
			raw, err := base64.StdEncoding.DecodeString(encoded)
			require.NoError(t, err)

			raw[at] ^= 1

			return base64.StdEncoding.EncodeToString(raw)
		}
	}

	require.NoError(t, verifySignature(both, line(0, func(string) string { return "untrusted comment: anything" }), program))

	for name, test := range map[string]struct {
		keys      []publicKey
		signature string
		program   []byte
		says      string
	}{
		"another program":       {both, signedByA, prehashOf(signedProgram + " "), "not one of this program"},
		"a key nobody trusts":   {both[1:], signedByA, program, "ECF20B1984ECE3B6 is not among"},
		"no key at all":         {nil, signedByA, program, "is not among"},
		"the ID of another key": {[]publicKey{{id: both[0].id, key: both[1].key}}, signedByA, program, "not one of this program"},
		"a changed signature":   {both, line(1, flip(20)), program, "not one of this program"},
		"a changed comment":     {both, line(2, func(text string) string { return text + "1" }), program, "comment was changed"},
		"a changed end":         {both, line(3, flip(5)), program, "comment was changed"},
		"the old way":           {both, signedTheOldWay, program, "legacy"},
		"another algorithm":     {both, line(1, flip(1)), program, "not one of minisign"},
		"nothing":               {both, "", program, "not one of minisign"},
		"too little":            {both, strings.Join(strings.Split(signedByA, "\n")[:3], "\n"), program, "not one of minisign"},
		"no base64":             {both, line(3, func(string) string { return "???" }), program, "not one of minisign"},
	} {
		require.ErrorContains(t, verifySignature(test.keys, test.signature, test.program), test.says, name)
	}
}

func TestPublicKeys(t *testing.T) {
	t.Parallel()

	short := base64.StdEncoding.EncodeToString(append([]byte("Ed12345678"), make([]byte, ed25519.PublicKeySize-1)...))
	other := base64.StdEncoding.EncodeToString(append([]byte("ED12345678"), make([]byte, ed25519.PublicKeySize)...))

	for _, raw := range []string{"", "x", keyA[1:], short, other, "untrusted comment: x\n" + keyA} {
		_, err := parsePublicKey(raw)
		require.Error(t, err, raw)
	}
}
