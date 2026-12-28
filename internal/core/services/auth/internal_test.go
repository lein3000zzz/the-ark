package auth

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

var cheap = HashCost{MemoryKiB: 8, Passes: 1, Threads: 1}

func TestPasswords(t *testing.T) {
	t.Parallel()

	p, err := newPasswords(cheap)
	require.NoError(t, err)

	first, err := p.hash(t.Context(), "correct horse")
	require.NoError(t, err)
	assert.Regexp(t, `^\$argon2id\$v=19\$m=8,t=1,p=1\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`, first)

	second, err := p.hash(t.Context(), "correct horse")
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "each has a salt of its own")

	for password, want := range map[string]bool{"correct horse": true, "Correct horse": false, "": false} {
		ok, err := p.verify(t.Context(), password, first)
		require.NoError(t, err)
		assert.Equal(t, want, ok, password)
	}

	require.NoError(t, p.verifyNobody(t.Context(), "correct horse"))
}

// The decoy must cost what a real hash costs, or its time would give it away.
func TestDecoyCostsTheSame(t *testing.T) {
	t.Parallel()

	p, err := newPasswords(DefaultHashCost())
	require.NoError(t, err)

	cost, salt, sum, err := parseHash(p.decoy)
	require.NoError(t, err)
	assert.Equal(t, HashCost{MemoryKiB: 65536, Passes: 3, Threads: 4}, cost)
	assert.Len(t, salt, saltSize)
	assert.Len(t, sum, hashSize)
}

func TestMalformedHashes(t *testing.T) {
	t.Parallel()

	p, err := newPasswords(cheap)
	require.NoError(t, err)

	good, err := p.hash(t.Context(), "x")
	require.NoError(t, err)

	for _, bad := range []string{
		"", "x", strings.Replace(good, "argon2id", "argon2i", 1), strings.Replace(good, "v=19", "v=16", 1),
		strings.Replace(good, "m=8", "m=0", 1), strings.Replace(good, "m=8", "m=4294967295", 1),
		strings.Replace(good, "t=1", "t=0", 1), strings.Replace(good, "p=1", "p=0", 1),
		good + "$", good[:strings.LastIndex(good, "$")+1], strings.Replace(good, "m=8,t=1,p=1", "nope", 1),
	} {
		_, err := p.verify(t.Context(), "x", bad)
		require.ErrorIs(t, err, errBadHash, bad)
	}
}

func TestHashingGivesUpWithTheRequest(t *testing.T) {
	t.Parallel()

	p, err := newPasswords(cheap)
	require.NoError(t, err)

	for range maxConcurrentHashes {
		p.slots <- struct{}{}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = p.hash(ctx, "x")
	require.ErrorIs(t, err, context.Canceled)
}

func TestCodeHashesAreKeyedAndBound(t *testing.T) {
	t.Parallel()

	h, id := codeHasher{key: []byte("one")}, uuid.New()

	again := codeHasher{key: []byte("one")}
	assert.Equal(t, h.otp(id, "123456"), again.otp(id, "123456"))
	assert.NotEqual(t, h.otp(id, "123456"), h.otp(uuid.New(), "123456"))
	assert.NotEqual(t, h.otp(id, "123456"), h.recovery(id, "123456"))
	assert.NotEqual(t, h.otp(id, "123456"), codeHasher{key: []byte("two")}.otp(id, "123456"))
	assert.Equal(t, h.recovery(id, "ABCD-2345"), h.recovery(id, "abcd 2345"))
}

func TestOTP(t *testing.T) {
	t.Parallel()

	for range 200 {
		code, err := newOTP()
		require.NoError(t, err)
		require.True(t, isOTP(code), code)
	}

	for _, bad := range []string{"", "12345", "1234567", "12345a", "١٢٣٤٥٦"} {
		assert.False(t, isOTP(bad), bad)
	}
}

func TestLimiterIsBounded(t *testing.T) {
	t.Parallel()

	now := time.Now()
	l := newLimiter(1, func() time.Time { return now })

	for i := range maxLimiterKeys + 100 {
		require.NoError(t, l.take(fmt.Sprint(i)))
	}

	assert.LessOrEqual(t, len(l.windows), maxLimiterKeys)

	now = now.Add(limitWindow)
	require.NoError(t, l.take("again"))
	assert.Len(t, l.windows, 1, "what has ended goes first")
}

func TestKeys(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "203.0.113.9", addressKey(domain.Client{IP: "203.0.113.9"}))
	assert.Equal(t, "2001:db8:1:2::/64", addressKey(domain.Client{IP: "2001:db8:1:2:3:4:5:6"}))
	assert.Equal(t, "unknown", addressKey(domain.Client{}))
	assert.NotEqual(t,
		accountKey(domain.Client{DirectTailnet: true}, "a"),
		accountKey(domain.Client{DirectTailnet: true, ViaCloudflare: true}, "a"))
}

func TestAgents(t *testing.T) {
	t.Parallel()

	const webkit = "AppleWebKit/537.36 (KHTML, like Gecko) "

	for agent, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0) " + webkit + "Chrome/140.0 Safari/537.36 Edg/140.0":  "Edge on Windows",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) " + webkit + "Version/18 Safari/605": "Safari on macOS",
		"Mozilla/5.0 (Linux; Android 15) " + webkit + "Chrome/140.0 Mobile Safari/537.36":   "Chrome on Android",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604":                 "Safari on iPhone",
		"curl/8.0": "curl",
		"":         "Unknown browser",
	} {
		assert.Equal(t, want, DescribeAgent(agent), agent)
	}

	// Postgres takes neither of these in a text.
	assert.Equal(t, "ab", cleanAgent("a\x00\xff\nb"))
	assert.LessOrEqual(t, len(cleanAgent(strings.Repeat("é", 1000))), maxAgentLength)
}
