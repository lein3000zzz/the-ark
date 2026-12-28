// Package config reads the server's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
)

const (
	defaultListenAddr     = ":8080"
	defaultAdminAddr      = "127.0.0.1:9090"
	defaultPublicURL      = "http://localhost:3000"
	defaultTrustedProxies = "172.16.0.0/12,127.0.0.1/32,::1/128"
	defaultLogLevel       = "info"
	defaultLogFormat      = "json"
	defaultGitHubRepo     = "lein3000zzz/the-ark"
	defaultGitHubAPIURL   = "https://api.github.com"
	defaultUpdaterURL     = "http://updater:8080"
	defaultCheckInterval  = "6h"
	defaultPluginMemory   = "256"

	minSecretKeyLength = 32
	// MinUpdaterTokenLength is the same for the updater, which does not start with less.
	MinUpdaterTokenLength = 32

	// GitHub answers 60 requests an hour without a token, to everyone at the same address.
	minCheckInterval = 10 * time.Minute
	maxCheckInterval = 30 * 24 * time.Hour

	// Less than this is not enough for a plugin that does nothing.
	minPluginMemory = 64
	maxPluginMemory = 64 * 1024
)

// Secret is a value that must not end up in a log or a response. Printing or encoding it
// gives a placeholder; Reveal gives the value.
type Secret string

const redacted = "[redacted]"

// Reveal returns the value itself.
func (s Secret) Reveal() string { return string(s) }

func (s Secret) String() string { return redacted }

// GoString covers %#v.
func (s Secret) GoString() string { return redacted }

// MarshalText covers JSON and the other text encoders.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Config is everything the server is told from outside.
type Config struct {
	DatabaseURL Secret
	SecretKey   Secret

	// ListenAddr serves the API. AdminAddr serves metrics and profiles: keep it internal.
	ListenAddr string
	AdminAddr  string

	// PublicURL is the origin people open, without a trailing slash.
	PublicURL string

	// AdminEmail and AdminPassword create the first account at the start, if there is none.
	// The address may stay after that, without the password.
	AdminEmail    string
	AdminPassword Secret

	LogLevel  logging.Level
	LogFormat logging.Format

	// Empty turns the exporter off.
	OTelEndpoint string
	PyroscopeURL string

	// TrustedProxies may say who the client is, in X-Forwarded-For, X-Forwarded-Proto and
	// CF-Connecting-IP. From anyone else those headers are ignored.
	TrustedProxies []netip.Prefix

	// TunnelProxies carry traffic from the public internet, such as the Tailscale address of
	// a server running cloudflared. Their headers are trusted like those of TrustedProxies,
	// but what they forward never counts as coming from the tailnet.
	TunnelProxies []netip.Prefix

	// ConnectorProxy is what the connectors go through to the systems they read from, or nil.
	ConnectorProxy *url.URL

	// PluginsDir is where plugins are that did not come with The Ark. Without it there are none.
	PluginsDir string
	// PluginTrustedKeys are public keys of minisign. If there are any, only plugins that were signed with
	// one of them run.
	PluginTrustedKeys []string
	// PluginMemoryMB is how much memory each of them can use.
	PluginMemoryMB int

	// AlertGroupWindow is how long an alert waits for others that belong into the same message, or 0 for
	// the usual time. No variable sets it: it is for tests, which cannot wait that long.
	AlertGroupWindow time.Duration

	// UpdateCheckInterval is how often to look for a new release by itself, or 0 for never.
	UpdateCheckInterval time.Duration
	// GitHubRepo is where the releases are, as owner/name. The token is for a private one.
	GitHubRepo   string
	GitHubToken  Secret
	GitHubAPIURL string

	// UpdaterURL is where the updater is. Without UpdaterToken there is none.
	UpdaterURL   string
	UpdaterToken Secret
}

// Load reads the settings through getenv, usually os.Getenv. An empty value counts as
// unset, as Docker Compose passes unset variables on as empty ones. The error names every
// setting that is wrong, not just the first.
func Load(getenv func(string) string) (Config, error) {
	var (
		cfg  Config
		errs []error
	)

	get := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}

		return fallback
	}
	check := func(name string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}

	var err error

	cfg.DatabaseURL = Secret(get("ARK_DATABASE_URL", ""))
	check("ARK_DATABASE_URL", validateDatabaseURL(cfg.DatabaseURL.Reveal()))

	cfg.SecretKey = Secret(get("ARK_SECRET_KEY", ""))
	check("ARK_SECRET_KEY", validateSecretKey(cfg.SecretKey.Reveal()))

	cfg.ListenAddr = get("ARK_LISTEN_ADDR", defaultListenAddr)
	check("ARK_LISTEN_ADDR", validateAddr(cfg.ListenAddr))

	cfg.AdminAddr = get("ARK_ADMIN_ADDR", defaultAdminAddr)
	check("ARK_ADMIN_ADDR", validateAddr(cfg.AdminAddr))

	cfg.PublicURL, err = parsePublicURL(get("ARK_PUBLIC_URL", defaultPublicURL))
	check("ARK_PUBLIC_URL", err)

	cfg.AdminEmail = get("ARK_ADMIN_EMAIL", "")
	// As it is, since spaces around a password are part of it.
	cfg.AdminPassword = Secret(getenv("ARK_ADMIN_PASSWORD"))
	check("ARK_ADMIN_PASSWORD", validateAdmin(cfg.AdminEmail, cfg.AdminPassword.Reveal()))

	cfg.LogLevel, err = parseLogLevel(get("ARK_LOG_LEVEL", defaultLogLevel))
	check("ARK_LOG_LEVEL", err)

	cfg.LogFormat, err = parseLogFormat(get("ARK_LOG_FORMAT", defaultLogFormat))
	check("ARK_LOG_FORMAT", err)

	cfg.OTelEndpoint = get("ARK_OTEL_ENDPOINT", "")
	check("ARK_OTEL_ENDPOINT", validateOptionalURL(cfg.OTelEndpoint))

	cfg.PyroscopeURL = get("ARK_PYROSCOPE_URL", "")
	check("ARK_PYROSCOPE_URL", validateOptionalURL(cfg.PyroscopeURL))

	cfg.TrustedProxies, err = parsePrefixes(get("ARK_TRUSTED_PROXIES", defaultTrustedProxies))
	check("ARK_TRUSTED_PROXIES", err)
	check("ARK_TRUSTED_PROXIES", refuseEveryone(cfg.TrustedProxies))

	cfg.TunnelProxies, err = parsePrefixes(get("ARK_TUNNEL_PROXIES", ""))
	check("ARK_TUNNEL_PROXIES", err)
	check("ARK_TUNNEL_PROXIES", refuseEveryone(cfg.TunnelProxies))

	cfg.ConnectorProxy, err = parseConnectorProxy(get("ARK_CONNECTOR_PROXY", ""))
	check("ARK_CONNECTOR_PROXY", err)

	cfg.PluginsDir = get("ARK_PLUGINS_DIR", "")
	check("ARK_PLUGINS_DIR", validatePluginsDir(cfg.PluginsDir))

	cfg.PluginTrustedKeys, err = parseTrustedKeys(get("ARK_PLUGIN_TRUSTED_KEYS", ""))
	check("ARK_PLUGIN_TRUSTED_KEYS", err)

	cfg.PluginMemoryMB, err = parsePluginMemory(get("ARK_PLUGIN_MEMORY_MB", defaultPluginMemory))
	check("ARK_PLUGIN_MEMORY_MB", err)

	cfg.UpdateCheckInterval, err = parseCheckInterval(get("ARK_UPDATE_CHECK_INTERVAL", defaultCheckInterval))
	check("ARK_UPDATE_CHECK_INTERVAL", err)

	cfg.GitHubRepo = get("ARK_GITHUB_REPO", defaultGitHubRepo)
	check("ARK_GITHUB_REPO", validateRepo(cfg.GitHubRepo))
	cfg.GitHubToken = Secret(get("ARK_GITHUB_TOKEN", ""))
	check("ARK_GITHUB_TOKEN", validateToken(cfg.GitHubToken.Reveal()))

	cfg.GitHubAPIURL = strings.TrimRight(get("ARK_GITHUB_API_URL", defaultGitHubAPIURL), "/")
	check("ARK_GITHUB_API_URL", validateOptionalURL(cfg.GitHubAPIURL))

	cfg.UpdaterURL = strings.TrimRight(get("ARK_UPDATER_URL", defaultUpdaterURL), "/")
	check("ARK_UPDATER_URL", validateOptionalURL(cfg.UpdaterURL))

	cfg.UpdaterToken = Secret(get("ARK_UPDATER_TOKEN", ""))
	check("ARK_UPDATER_TOKEN", validateUpdaterToken(cfg.UpdaterToken.Reveal()))

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration:\n%w", err)
	}

	return cfg, nil
}

// The parse error is dropped on purpose: it quotes the URL, password included.
func validateDatabaseURL(raw string) error {
	if raw == "" {
		return errors.New("required, such as postgres://user:password@host:5432/database")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("not a valid URL")
	}

	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return errors.New("must start with postgres:// or postgresql://")
	}

	if parsed.Host == "" {
		return errors.New("has no host")
	}

	return nil
}

func validateSecretKey(key string) error {
	if key == "" {
		return errors.New("required, make one with: openssl rand -base64 32")
	}

	if len(key) < minSecretKeyLength {
		return fmt.Errorf("must be at least %d characters, make one with: openssl rand -base64 32", minSecretKeyLength)
	}

	return nil
}

func validateAdmin(email, password string) error {
	if email == "" && password != "" {
		return errors.New("needs ARK_ADMIN_EMAIL too")
	}

	return nil
}

func validateAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("must be host:port or :port: %w", err)
	}

	const portBits = 16
	if _, err := strconv.ParseUint(port, 10, portBits); err != nil {
		return fmt.Errorf("bad port %q", port)
	}

	return nil
}

func parsePublicURL(raw string) (string, error) {
	parsed, err := parseHTTPURL(raw)
	if err != nil {
		return "", err
	}

	if strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("must be an origin alone, such as https://ark.example.com")
	}

	return parsed.Scheme + "://" + strings.ToLower(parsed.Host), nil
}

func validateOptionalURL(raw string) error {
	if raw == "" {
		return nil
	}

	_, err := parseHTTPURL(raw)

	return err
}

func parseCheckInterval(raw string) (time.Duration, error) {
	interval, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration, such as 6h or 90m", raw)
	}

	if interval != 0 && (interval < minCheckInterval || interval > maxCheckInterval) {
		return 0, fmt.Errorf("must be from %s to %s, or 0 to check only when asked", minCheckInterval, maxCheckInterval)
	}

	return interval, nil
}

// repository is an owner and a name as GitHub allows them, which are safe in a path as they are.
var repository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

func validateRepo(raw string) error {
	if !repository.MatchString(raw) || strings.HasSuffix(raw, "/.") || strings.HasSuffix(raw, "/..") {
		return errors.New("must be owner/name, such as " + defaultGitHubRepo)
	}

	return nil
}

// validateToken keeps out what cannot be sent in a header, without repeating it.
func validateToken(token string) error {
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("must not have spaces, line breaks or special characters in it")
	}

	return nil
}

func validateUpdaterToken(token string) error {
	if token != "" && len(token) < MinUpdaterTokenLength {
		return fmt.Errorf("must be at least %d characters, make one with: openssl rand -hex 32", MinUpdaterTokenLength)
	}

	return validateToken(token)
}

func parseConnectorProxy(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil //nolint:nilnil // No proxy is the usual case.
	}

	return parseHTTPURL(raw)
}

func validatePluginsDir(dir string) error {
	if dir != "" && (!filepath.IsAbs(dir) || filepath.Clean(dir) == string(filepath.Separator)) {
		return errors.New("must be the whole path of a directory, such as /var/lib/ark/plugins")
	}

	return nil
}

// trustedKey is what a public key of minisign looks like: the two letters that name the algorithm, and 40
// bytes.
var trustedKey = regexp.MustCompile(`^RW[A-Za-z0-9+/]{54}$`)

func parseTrustedKeys(raw string) ([]string, error) {
	keys := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })

	for _, key := range keys {
		if !trustedKey.MatchString(key) {
			return nil, fmt.Errorf("%q is not a public key of minisign, which is the line in minisign.pub that begins with RW", key)
		}
	}

	return keys, nil
}

func parsePluginMemory(raw string) (int, error) {
	memory, err := strconv.Atoi(raw)
	if err != nil || memory < minPluginMemory || memory > maxPluginMemory {
		return 0, fmt.Errorf("must be a number of megabytes from %d to %d", minPluginMemory, maxPluginMemory)
	}

	return memory, nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("not a valid URL")
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("must start with http:// or https://")
	}

	if parsed.Hostname() == "" {
		return nil, errors.New("has no host")
	}

	if parsed.User != nil {
		return nil, errors.New("must not contain credentials")
	}

	return parsed, nil
}

func parseLogLevel(raw string) (logging.Level, error) {
	switch strings.ToLower(raw) {
	case "trace":
		return logging.LevelTrace, nil
	case "debug":
		return logging.LevelDebug, nil
	case "info":
		return logging.LevelInfo, nil
	case "warn", "warning":
		return logging.LevelWarn, nil
	case "error":
		return logging.LevelError, nil
	default:
		return logging.LevelInfo, fmt.Errorf("%q is not one of trace, debug, info, warn, error", raw)
	}
}

func parseLogFormat(raw string) (logging.Format, error) {
	switch strings.ToLower(raw) {
	case "json":
		return logging.FormatJSON, nil
	case "text":
		return logging.FormatText, nil
	default:
		return logging.FormatJSON, fmt.Errorf("%q is not json or text", raw)
	}
}

// parsePrefixes reads addresses and ranges separated by commas or spaces. A lone address
// is a range of one.
func parsePrefixes(raw string) ([]netip.Prefix, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})

	prefixes := make([]netip.Prefix, 0, len(fields))

	for _, field := range fields {
		prefix, err := parsePrefix(field)
		if err != nil {
			return nil, err
		}

		prefixes = append(prefixes, prefix)
	}

	return prefixes, nil
}

func parsePrefix(raw string) (netip.Prefix, error) {
	if !strings.Contains(raw, "/") {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("%q is not an address or a range", raw)
		}

		addr = addr.Unmap()

		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}

	prefix, err := netip.ParsePrefix(raw)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or a range", raw)
	}

	// Client addresses are compared unmapped, so a mapped range would never match.
	if prefix.Addr().Is4In6() {
		const mappedBits = 96
		if prefix.Bits() < mappedBits {
			return netip.Prefix{}, fmt.Errorf("%q mixes IPv4 and IPv6: write the IPv4 range itself", raw)
		}

		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-mappedBits)
	}

	return prefix.Masked(), nil
}

// refuseEveryone rejects a range that trusts the whole internet to name its own address.
func refuseEveryone(prefixes []netip.Prefix) error {
	for _, prefix := range prefixes {
		if prefix.Bits() == 0 {
			return fmt.Errorf("%s would let any client choose its own address: list the proxies instead", prefix)
		}
	}

	return nil
}
