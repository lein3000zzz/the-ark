// Package semver reads and compares versions such as 1.2.3 and 1.2.3-beta.1. It is strict: what
// it accepts is safe as an argument, in an environment file and as the tag of an image.
package semver

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// maxLength is more than any real version, and less than an image tag may have.
const maxLength = 64

// The grammar of semver.org without build metadata, which the tag of an image cannot have. Go's
// $ matches at the very end alone, so a line break after the version is no version either.
var pattern = regexp.MustCompile(
	`^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})` +
		`(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?$`)

// Version is a parsed version.
type Version struct {
	major, minor, patch int
	pre                 []string
}

// Parse reads a version without a v before it, and says whether it is one.
func Parse(raw string) (Version, bool) {
	if len(raw) > maxLength {
		return Version{}, false
	}

	parts := pattern.FindStringSubmatch(raw)
	if parts == nil {
		return Version{}, false
	}

	var (
		v       Version
		numbers = []*int{&v.major, &v.minor, &v.patch}
	)

	for i, target := range numbers {
		// Nine digits always fit.
		*target, _ = strconv.Atoi(parts[i+1])
	}

	if parts[4] != "" {
		v.pre = strings.Split(parts[4], ".")
	}

	return v, true
}

// Stable says whether raw is a version that is not a pre-release.
func Stable(raw string) bool {
	v, ok := Parse(raw)

	return ok && !v.Prerelease()
}

// FromTag returns the version of a release's tag, such as 1.2.3 for v1.2.3.
func FromTag(tag string) (Version, bool) {
	raw, ok := strings.CutPrefix(tag, "v")
	if !ok {
		return Version{}, false
	}

	return Parse(raw)
}

// Prerelease says whether the version comes before the release of the same number.
func (v Version) Prerelease() bool { return len(v.pre) > 0 }

func (v Version) String() string {
	text := strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor) + "." + strconv.Itoa(v.patch)
	if v.Prerelease() {
		text += "-" + strings.Join(v.pre, ".")
	}

	return text
}

// Compare returns a number below, equal to or above 0 when a comes before b, is the same or
// comes after it.
func Compare(a, b Version) int {
	if order := cmp.Or(cmp.Compare(a.major, b.major), cmp.Compare(a.minor, b.minor), cmp.Compare(a.patch, b.patch)); order != 0 {
		return order
	}

	switch {
	case !a.Prerelease() && !b.Prerelease():
		return 0
	case !a.Prerelease():
		return 1
	case !b.Prerelease():
		return -1
	}

	for i := range min(len(a.pre), len(b.pre)) {
		if order := comparePart(a.pre[i], b.pre[i]); order != 0 {
			return order
		}
	}

	return cmp.Compare(len(a.pre), len(b.pre))
}

// comparePart compares numbers by their value, and has them before everything else.
func comparePart(a, b string) int {
	aNumber, bNumber := isNumber(a), isNumber(b)

	switch {
	case aNumber && bNumber:
		// Without leading zeros, the longer one is larger. They may be too large for an int.
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	case aNumber:
		return -1
	case bNumber:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func isNumber(part string) bool {
	return !strings.ContainsFunc(part, func(r rune) bool { return r < '0' || r > '9' })
}

// Newer says whether candidate comes after current. If either is not a version, as in a build
// that is not a release, nobody can tell, and it is not.
func Newer(candidate, current string) bool {
	a, ok := Parse(candidate)
	if !ok {
		return false
	}

	b, ok := Parse(current)

	return ok && Compare(a, b) > 0
}
