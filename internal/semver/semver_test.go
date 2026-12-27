package semver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/semver"
)

func TestParse(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"0.0.0", "1.2.3", "10.20.30", "1.0.0-beta.1", "1.0.0-0.x-y.7", "999999999.0.1"} {
		v, ok := semver.Parse(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, raw, v.String())
	}
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		"", "1", "1.2", "1.2.3.4", "v1.2.3", "latest", "dev", "01.2.3", "1.02.3", "1.2.3-", "1.2.3-01", "1.2.3-a..b",
		"1.2.3+build", " 1.2.3", "1.2.3 ", "1.2.3\n", "\n1.2.3", "1.2.3\nEVIL=1", "1.2.3;reboot", "1.2.3 --pull", "$(id)",
		"--version", "1.2.3-`id`", "1.2.3-ä", "-1.2.3", "9999999999.0.0", "1.2.3-" + strings.Repeat("a", 64), "١.2.3",
	} {
		_, ok := semver.Parse(raw)
		assert.False(t, ok, "%q", raw)
		assert.False(t, semver.Stable(raw), "%q", raw)
	}
}

func TestStable(t *testing.T) {
	t.Parallel()

	assert.True(t, semver.Stable("1.2.3"))
	assert.False(t, semver.Stable("1.2.3-rc.1"))
}

func TestFromTag(t *testing.T) {
	t.Parallel()

	v, ok := semver.FromTag("v1.2.3")
	require.True(t, ok)
	assert.Equal(t, "1.2.3", v.String())

	for _, tag := range []string{"1.2.3", "vv1.2.3", "v1.2", "web-v1.2.3", "nightly"} {
		_, ok := semver.FromTag(tag)
		assert.False(t, ok, tag)
	}
}

// The order that semver.org gives as its example, and around it.
func TestCompare(t *testing.T) {
	t.Parallel()

	ordered := []string{
		"0.0.9", "0.0.10", "0.1.0", "0.10.0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta",
		"1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-beta.99999999999999999999", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.2.0",
		"1.10.0", "2.0.0", "10.0.0",
	}

	for i, a := range ordered {
		for j, b := range ordered {
			left, ok := semver.Parse(a)
			require.True(t, ok, a)

			right, ok := semver.Parse(b)
			require.True(t, ok, b)

			switch order := semver.Compare(left, right); {
			case i < j:
				assert.Negative(t, order, "%s < %s", a, b)
			case i > j:
				assert.Positive(t, order, "%s > %s", a, b)
			default:
				assert.Zero(t, order, a)
			}

			assert.Equal(t, i > j, semver.Newer(a, b), "%s newer than %s", a, b)
		}
	}
}

func TestNothingIsNewerThanABuildWithoutAVersion(t *testing.T) {
	t.Parallel()

	for _, current := range []string{"dev", "", "ci", "v1.0.0", "unknown"} {
		assert.False(t, semver.Newer("9.9.9", current), current)
	}

	assert.False(t, semver.Newer("latest", "1.0.0"))
}
