package httpapi

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestStrangerLimits(t *testing.T) {
	t.Parallel()

	limits, clock := newStrangerLimits(), time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	limits.now = func() time.Time { return clock }

	one, neighbour := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::ffff")

	for range strangerRequests {
		require.NoError(t, limits.take(one))
	}

	var limited *domain.RateLimitError

	clock = clock.Add(strangerWindow / 4)
	require.ErrorAs(t, limits.take(neighbour), &limited, "one network is one visitor")
	assert.Equal(t, strangerWindow*3/4, limited.RetryAfter)
	require.NoError(t, limits.take(netip.MustParseAddr("2001:db8:0:1::1")))
	require.NoError(t, limits.take(netip.MustParseAddr("203.0.113.9")))
	require.NoError(t, limits.take(netip.Addr{}), "one that is not known")

	clock = clock.Add(strangerWindow)
	require.NoError(t, limits.take(one))

	for i := range uint32(maxStrangers + 100) {
		var raw [4]byte

		binary.BigEndian.PutUint32(raw[:], i)
		require.NoError(t, limits.take(netip.AddrFrom4(raw)))
	}

	assert.LessOrEqual(t, len(limits.requests), maxStrangers)
}

func TestStreamLimits(t *testing.T) {
	t.Parallel()

	limits, one := newStrangerLimits(), netip.MustParseAddr("203.0.113.9")

	leave, err := limits.openStream(one)
	require.NoError(t, err)

	for range strangerStreams - 1 {
		_, err := limits.openStream(one)
		require.NoError(t, err)
	}

	_, err = limits.openStream(one)
	require.Error(t, err)

	leave()
	leave()

	_, err = limits.openStream(one)
	require.NoError(t, err)
	_, err = limits.openStream(one)
	require.Error(t, err, "leaving twice makes room for one")

	for i := range allStreams - strangerStreams {
		_, err := limits.openStream(netip.AddrFrom4([4]byte{10, 0, byte(i / 250), byte(i % 250)}))
		require.NoError(t, err)
	}

	_, err = limits.openStream(netip.MustParseAddr("198.51.100.1"))
	require.Error(t, err, "there is an end to all of them together")
}
