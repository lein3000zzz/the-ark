package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

const (
	tokenSize = 32

	otpDigits = 6
	otpSpace  = 1_000_000

	recoveryCodes      = 10
	recoveryCodeLength = 8
	// Letters and digits that are not mistaken for one another: no 0, O, 1 or I.
	recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// newToken returns a secret for a cookie, and the hash that is stored of it. The token is
// random enough that a plain hash cannot be reversed.
func newToken() (token string, hash []byte, err error) {
	raw := make([]byte, tokenSize)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("make token: %w", err)
	}

	token = base64.RawURLEncoding.EncodeToString(raw)

	return token, hashToken(token), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}

func newOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(otpSpace))
	if err != nil {
		return "", fmt.Errorf("make code: %w", err)
	}

	return fmt.Sprintf("%0*d", otpDigits, n), nil
}

// newRecoveryCodes returns codes such as K7MW-2QXP, of 40 random bits each.
func newRecoveryCodes() ([]string, error) {
	codes := make([]string, recoveryCodes)

	for i := range codes {
		raw := make([]byte, recoveryCodeLength)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("make recovery codes: %w", err)
		}

		for j, b := range raw {
			// The alphabet has 32 letters, so every byte falls on each equally often.
			raw[j] = recoveryAlphabet[int(b)%len(recoveryAlphabet)]
		}

		codes[i] = string(raw[:recoveryCodeLength/2]) + "-" + string(raw[recoveryCodeLength/2:])
	}

	return codes, nil
}

// normalizeCode forgives how a code was typed: small letters, spaces and dashes.
func normalizeCode(raw string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}

		return r
	}, strings.ToUpper(raw))
}

func isOTP(code string) bool {
	return len(code) == otpDigits && !strings.ContainsFunc(code, func(r rune) bool { return r < '0' || r > '9' })
}

func isRecoveryCode(code string) bool {
	return len(code) == recoveryCodeLength &&
		!strings.ContainsFunc(code, func(r rune) bool { return !strings.ContainsRune(recoveryAlphabet, r) })
}

// codeHasher makes the hashes that are stored of short codes. A code has few enough
// possibilities to try them all, so the hash is keyed: the database alone does not help.
type codeHasher struct{ key []byte }

// otp binds a code to its challenge, so that it is of no use for another.
func (h codeHasher) otp(challenge uuid.UUID, code string) []byte {
	return h.sum("otp", challenge, code)
}

func (h codeHasher) recovery(user uuid.UUID, code string) []byte {
	return h.sum("recovery", user, normalizeCode(code))
}

func (h codeHasher) sum(purpose string, owner uuid.UUID, code string) []byte {
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(purpose + ":" + owner.String() + ":" + code))

	return mac.Sum(nil)
}
