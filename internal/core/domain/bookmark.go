package domain

import (
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Limits on bookmarks.
const (
	MaxBookmarks         = 500
	MaxURLLength         = 2048
	MaxDescriptionLength = 500
	MaxIconLetters       = 16

	// DefaultGroup is where a bookmark goes that names no group.
	DefaultGroup = "Services"
)

// UptimeWindow is how far back the uptime of a bookmark's service goes.
const UptimeWindow = 24 * time.Hour

// UptimePct turns the part of the time that a service was up into a percentage with one digit
// after the point. It is not rounded up to 100, which would hide an outage.
func UptimePct(share float64) float64 {
	// What is a little under a whole step is only how fractions are stored.
	const rounding = 1e-6

	return math.Floor(min(max(share, 0), 1)*1000+rounding) / 10
}

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// ProbeType is how The Ark finds out whether what a bookmark leads to is up.
type ProbeType string

// The ways to find out.
const (
	ProbeNone ProbeType = "none"
	ProbeHTTP ProbeType = "http"
	ProbeTCP  ProbeType = "tcp"
)

// Probe is how, where and how often to look.
type Probe struct {
	Type ProbeType
	// Target is an address for ProbeHTTP and a host:port for ProbeTCP. Empty is the
	// bookmark's own address.
	Target        string
	IntervalSec   int
	TLSSkipVerify bool
}

// Bookmark is a link to a service.
type Bookmark struct {
	ID          uuid.UUID
	Group       string
	Title       string
	URL         string
	Description string
	// Icon is empty, a few letters or an emoji, or the address of a picture.
	Icon  string
	Probe Probe
	// ProbeAssertions is what an HTTP probe expects of an answer.
	ProbeAssertions ProbeAssertions
	Position        int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// BookmarkPlace is where a bookmark goes when they are put in another order.
type BookmarkPlace struct {
	ID uuid.UUID
	// Group is the group it moves to, or nil to stay in its own.
	Group *string
}

// Normalize returns the bookmark ready to be stored, or says what is wrong with it.
func (b Bookmark) Normalize() (Bookmark, error) {
	var err error

	if b.Title, err = NormalizeName(b.Title); err != nil {
		return Bookmark{}, Invalid("the title must have 1 to %d characters, on one line", MaxNameLength)
	}

	if b.Group, err = NormalizeGroup(b.Group); err != nil {
		return Bookmark{}, err
	}

	if b.URL, err = NormalizeLink(b.URL); err != nil {
		return Bookmark{}, err
	}

	b.Description = strings.TrimSpace(b.Description)
	if utf8.RuneCountInString(b.Description) > MaxDescriptionLength || !cleanLine(b.Description) {
		return Bookmark{}, Invalid("the description must be at most %d characters, on one line", MaxDescriptionLength)
	}

	if b.Icon, err = normalizeIcon(b.Icon); err != nil {
		return Bookmark{}, err
	}

	if b.Probe, err = b.Probe.normalize(b.URL); err != nil {
		return Bookmark{}, err
	}

	if b.ProbeAssertions, err = b.ProbeAssertions.Normalize(); err != nil {
		return Bookmark{}, err
	}

	return b, nil
}

// NormalizeGroup returns the name of a group, which is DefaultGroup for an empty one.
func NormalizeGroup(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return DefaultGroup, nil
	}

	group, err := NormalizeName(raw)
	if err != nil {
		return "", Invalid("the group must have at most %d characters, on one line", MaxNameLength)
	}

	return group, nil
}

// NormalizeLink returns an address that is safe to put into a page as a link. Only http and
// https are: a javascript: address would run with the rights of whoever clicks it.
func NormalizeLink(raw string) (string, error) {
	raw = strings.TrimSpace(raw)

	if len(raw) > MaxURLLength || !cleanLine(raw) {
		return "", Invalid("the address is longer than %d characters or has control characters", MaxURLLength)
	}

	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) || parsed.Hostname() == "" {
		return "", Invalid("the address must start with http:// or https:// and name a host")
	}

	if parsed.User != nil {
		return "", Invalid("the address must not have a user name or password in it")
	}

	return parsed.String(), nil
}

func normalizeIcon(raw string) (string, error) {
	icon := strings.TrimSpace(raw)

	if strings.ContainsAny(icon, ":/") {
		link, err := NormalizeLink(icon)
		if err != nil {
			return "", Invalid("the icon must be an emoji, a few letters, or an address that starts with http:// or https://")
		}

		return link, nil
	}

	if utf8.RuneCountInString(icon) > MaxIconLetters || !cleanLine(icon) {
		return "", Invalid("the icon must be at most %d characters, or the address of a picture", MaxIconLetters)
	}

	return icon, nil
}

func (p Probe) normalize(link string) (Probe, error) {
	p.Target = strings.TrimSpace(p.Target)

	if p.Type == "" {
		p.Type = ProbeNone
	}

	if p.IntervalSec == 0 {
		p.IntervalSec = DefaultProbeIntervalSec
	}

	if err := validInterval(p.IntervalSec); err != nil {
		return Probe{}, err
	}

	if len(p.Target) > MaxURLLength || !cleanLine(p.Target) {
		return Probe{}, Invalid("the probe's target is longer than %d characters or has control characters", MaxURLLength)
	}

	// Without a probe the target only waits for one, and is checked then.
	if p.Type == ProbeNone || (p.Type == ProbeHTTP && p.Target == "") {
		return p, nil
	}

	var err error

	switch p.Type {
	case ProbeHTTP:
		if p.Target, err = NormalizeLink(p.Target); err != nil {
			return Probe{}, Invalid("the target of an HTTP probe must be an address that starts with http:// or https://")
		}
	case ProbeTCP:
		if _, err = p.Address(link); err != nil {
			return Probe{}, err
		}
	default:
		return Probe{}, Invalid("the probe must be one of none, http and tcp")
	}

	return p, nil
}

// Address returns what to connect to: an address for ProbeHTTP and a host:port for ProbeTCP.
func (p Probe) Address(link string) (string, error) {
	if p.Type != ProbeTCP {
		if p.Target == "" {
			return link, nil
		}

		return p.Target, nil
	}

	if p.Target == "" {
		return hostPort(link)
	}

	host, port, err := net.SplitHostPort(p.Target)
	if err != nil || !validHost(strings.ToLower(host)) || !validPort(port) {
		return "", Invalid("the target of a TCP probe must be a host and a port, such as nas.example.com:22")
	}

	return p.Target, nil
}

func hostPort(link string) (string, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Hostname() == "" {
		return "", Invalid("the address has no host to connect to")
	}

	port := parsed.Port()

	switch {
	case port != "":
	case parsed.Scheme == schemeHTTPS:
		port = "443"
	default:
		port = "80"
	}

	return net.JoinHostPort(parsed.Hostname(), port), nil
}

func validPort(raw string) bool {
	port, err := strconv.Atoi(raw)

	return err == nil && port >= 1 && port <= maxPort
}

func cleanLine(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
}
