package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Hashing takes 64 MiB each time, so only a few run at once: a flood of sign-ins waits
// instead of using up the memory.
const maxConcurrentHashes = 4

const (
	saltSize = 16
	hashSize = 32

	// Bounds on what a stored hash may ask for.
	maxHashMemory  = 1 << 20 // KiB
	maxHashPasses  = 16
	maxHashThreads = 16
	maxHashSize    = 64
)

var errBadHash = errors.New("the stored password hash is malformed")

// HashCost is how much work one hash takes.
type HashCost struct {
	MemoryKiB uint32
	Passes    uint32
	Threads   uint8
}

// DefaultHashCost is the second recommendation of RFC 9106, for when 2 GiB is too much.
func DefaultHashCost() HashCost { return HashCost{MemoryKiB: 64 * 1024, Passes: 3, Threads: 4} }

// passwords hashes and checks passwords with Argon2id.
type passwords struct {
	cost  HashCost
	slots chan struct{}
	// decoy is the hash of a password nobody knows, checked when there is no account.
	decoy string
}

func newPasswords(cost HashCost) (*passwords, error) {
	salt, err := newSalt()
	if err != nil {
		return nil, err
	}

	return &passwords{
		cost:  cost,
		slots: make(chan struct{}, maxConcurrentHashes),
		decoy: encodeHash(cost, salt, derive(rand.Text(), salt, cost, hashSize)),
	}, nil
}

// hash returns the password's hash in PHC form, with the salt and the cost in it.
func (p *passwords) hash(ctx context.Context, password string) (string, error) {
	salt, err := newSalt()
	if err != nil {
		return "", err
	}

	sum, err := p.sum(ctx, password, salt, p.cost, hashSize)
	if err != nil {
		return "", err
	}

	return encodeHash(p.cost, salt, sum), nil
}

// verify says whether the password is the one that was hashed.
func (p *passwords) verify(ctx context.Context, password, encoded string) (bool, error) {
	cost, salt, want, err := parseHash(encoded)
	if err != nil {
		return false, err
	}

	got, err := p.sum(ctx, password, salt, cost, len(want))
	if err != nil {
		return false, err
	}

	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// verifyNobody takes as long as verify does and never succeeds. Without it, a quick answer
// would tell which addresses have no account.
func (p *passwords) verifyNobody(ctx context.Context, password string) error {
	_, err := p.verify(ctx, password, p.decoy)

	return err
}

func (p *passwords) sum(ctx context.Context, password string, salt []byte, cost HashCost, size int) ([]byte, error) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	return derive(password, salt, cost, size), nil
}

func newSalt() ([]byte, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("make salt: %w", err)
	}

	return salt, nil
}

func derive(password string, salt []byte, cost HashCost, size int) []byte {
	//nolint:gosec // G115: size is hashSize or at most maxHashSize.
	return argon2.IDKey([]byte(password), salt, cost.Passes, cost.MemoryKiB, cost.Threads, uint32(size))
}

func encodeHash(cost HashCost, salt, sum []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, cost.MemoryKiB, cost.Passes, cost.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(sum))
}

func parseHash(encoded string) (cost HashCost, salt, sum []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return HashCost{}, nil, nil, errBadHash
	}

	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &cost.MemoryKiB, &cost.Passes, &cost.Threads); err != nil {
		return HashCost{}, nil, nil, errBadHash
	}

	if cost.MemoryKiB == 0 || cost.MemoryKiB > maxHashMemory || cost.Passes == 0 || cost.Passes > maxHashPasses ||
		cost.Threads == 0 || cost.Threads > maxHashThreads {
		return HashCost{}, nil, nil, errBadHash
	}

	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[4])
	sum, sumErr := base64.RawStdEncoding.DecodeString(parts[5])

	if saltErr != nil || sumErr != nil || len(salt) == 0 || len(sum) == 0 || len(sum) > maxHashSize {
		return HashCost{}, nil, nil, errBadHash
	}

	return cost, salt, sum, nil
}
