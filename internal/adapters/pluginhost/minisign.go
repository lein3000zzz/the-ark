package pluginhost

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// The parts of what minisign writes, in bytes.
const (
	algorithmSize = 2
	keyIDSize     = 8

	// A key is always for Ed. A signature that says ED is of the BLAKE2b-512 of a file, and one that says
	// Ed of the file itself. That is how minisign once did it, and it takes all of a program in the memory
	// at once, so those are not taken.
	keyAlgorithm       = "Ed"
	signatureAlgorithm = "ED"
	legacyAlgorithm    = "Ed"

	commentPrefix = "untrusted comment:"
	trustedPrefix = "trusted comment: "
)

type publicKey struct {
	id  [keyIDSize]byte
	key ed25519.PublicKey
}

// String is the ID as minisign writes it.
func (k publicKey) String() string { return keyName(k.id) }

func keyName(id [keyIDSize]byte) string {
	return fmt.Sprintf("%016X", binary.LittleEndian.Uint64(id[:]))
}

// ValidPublicKey says what is wrong with a public key of minisign, if anything.
func ValidPublicKey(raw string) error {
	_, err := parsePublicKey(raw)

	return err
}

// parsePublicKey reads the last line of a minisign.pub.
func parsePublicKey(raw string) (publicKey, error) {
	content, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(content) != algorithmSize+keyIDSize+ed25519.PublicKeySize || string(content[:algorithmSize]) != keyAlgorithm {
		return publicKey{}, errors.New("a public key of minisign is one line that begins with RW")
	}

	content = content[algorithmSize:]

	return publicKey{id: [keyIDSize]byte(content[:keyIDSize]), key: content[keyIDSize:]}, nil
}

type signature struct {
	id        [keyIDSize]byte
	signature []byte
	// comment is signed too, along with the signature.
	comment string
	global  []byte
}

// parseSignature reads a .minisig: a comment, the signature, a comment that is signed, and the signature
// of that.
func parseSignature(text string) (signature, error) {
	malformed := errors.New("it is not one of minisign")

	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], commentPrefix) || !strings.HasPrefix(lines[2], trustedPrefix) {
		return signature{}, malformed
	}

	content, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil || len(content) != algorithmSize+keyIDSize+ed25519.SignatureSize {
		return signature{}, malformed
	}

	switch string(content[:algorithmSize]) {
	case signatureAlgorithm:
	case legacyAlgorithm:
		return signature{}, errors.New("it is of the legacy kind, sign the program again with a current minisign")
	default:
		return signature{}, malformed
	}

	global, err := base64.StdEncoding.DecodeString(lines[3])
	if err != nil || len(global) != ed25519.SignatureSize {
		return signature{}, malformed
	}

	content = content[algorithmSize:]

	return signature{
		id: [keyIDSize]byte(content[:keyIDSize]), signature: content[keyIDSize:], comment: strings.TrimPrefix(lines[2], trustedPrefix), global: global,
	}, nil
}

// newPrehash returns what a signature is of.
func newPrehash() hash.Hash {
	// It fails for a key that is too long alone, and there is none.
	prehash, _ := blake2b.New512(nil)

	return prehash
}

// verifySignature says whether one of the keys has signed a file with this prehash.
func verifySignature(keys []publicKey, text string, prehash []byte) error {
	given, err := parseSignature(text)
	if err != nil {
		return err
	}

	for _, trusted := range keys {
		if trusted.id != given.id {
			continue
		}

		// The order does not matter, as both have to be right.
		if !ed25519.Verify(trusted.key, prehash, given.signature) {
			return fmt.Errorf("it is not one of this program by the key %s", trusted)
		}

		if !ed25519.Verify(trusted.key, bytes.Join([][]byte{given.signature, []byte(given.comment)}, nil), given.global) {
			return errors.New("its comment was changed")
		}

		return nil
	}

	return fmt.Errorf("the key %s is not among the trusted ones", keyName(given.id))
}
