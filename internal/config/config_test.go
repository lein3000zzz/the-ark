package config_test

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/config"
)

const (
	testDatabaseURL = "postgres://ark:hunter2@localhost:5432/ark"
	testSecretKey   = "0123456789abcdef0123456789abcdef"
)

func env(overrides map[string]string) func(string) string {
	values := map[string]string{
		"ARK_DATABASE_URL": testDatabaseURL,
		"ARK_SECRET_KEY":   testSecretKey,
	}
	for name, value := range overrides {
		values[name] = value
	}

	return func(name string) string { return values[name] }
}

func prefixes(raw ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, 0, len(raw))
	for _, value := range raw {
		parsed = append(parsed, netip.MustParsePrefix(value))
	}

	return parsed
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(env(nil))
	require.NoError(t, err)

	assert.Equal(t, testDatabaseURL, cfg.DatabaseURL.Reveal())
	assert.Equal(t, testSecretKey, cfg.SecretKey.Reveal())
	assert.Equal(t, ":8080", cfg.ListenAddr)
	assert.Equal(t, "127.0.0.1:9090", cfg.AdminAddr)
	assert.Equal(t, "http://localhost:3000", cfg.PublicURL)
	assert.Equal(t, logging.LevelInfo, cfg.LogLevel)
	assert.Equal(t, logging.FormatJSON, cfg.LogFormat)
	assert.Empty(t, cfg.OTelEndpoint)
	assert.Empty(t, cfg.PyroscopeURL)
	assert.Equal(t, prefixes("172.16.0.0/12", "127.0.0.1/32", "::1/128"), cfg.TrustedProxies)
	assert.Empty(t, cfg.TunnelProxies)
	assert.Nil(t, cfg.ConnectorProxy)
	assert.Empty(t, cfg.PluginsDir)
	assert.Empty(t, cfg.PluginTrustedKeys)
	assert.Equal(t, 256, cfg.PluginMemoryMB)
	assert.Equal(t, 6*time.Hour, cfg.UpdateCheckInterval)
	assert.Equal(t, "lein3000zzz/the-ark", cfg.GitHubRepo)
	assert.Empty(t, cfg.GitHubToken)
	assert.Equal(t, "https://api.github.com", cfg.GitHubAPIURL)
	assert.Equal(t, "http://updater:8080", cfg.UpdaterURL)
	assert.Empty(t, cfg.UpdaterToken)
}

func TestLoadPlugins(t *testing.T) {
	t.Parallel()

	const key = "RWS24+yEGQvy7Amr75g/JC9m1VjKoKJufgAyq694YzpjuVSXFsN3HTzq"

	cfg, err := config.Load(env(map[string]string{
		"ARK_PLUGINS_DIR": "/var/lib/ark/plugins", "ARK_PLUGIN_TRUSTED_KEYS": key + ", " + key, "ARK_PLUGIN_MEMORY_MB": "512",
	}))
	require.NoError(t, err)
	assert.Equal(t, "/var/lib/ark/plugins", cfg.PluginsDir)
	assert.Equal(t, []string{key, key}, cfg.PluginTrustedKeys)
	assert.Equal(t, 512, cfg.PluginMemoryMB)

	for name, values := range map[string][]string{
		"ARK_PLUGINS_DIR": {"plugins", "/", "../plugins"}, "ARK_PLUGIN_TRUSTED_KEYS": {"x", key + "," + key[1:]},
		"ARK_PLUGIN_MEMORY_MB": {"0", "63", "-1", "lots", "1000000"},
	} {
		for _, value := range values {
			_, err := config.Load(env(map[string]string{name: value}))
			require.ErrorContains(t, err, name, value)
		}
	}
}

func TestLoadUpdates(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(env(map[string]string{
		"ARK_UPDATE_CHECK_INTERVAL": "90m",
		"ARK_GITHUB_REPO":           "ada/ark.fork",
		"ARK_GITHUB_TOKEN":          "github_pat_secret",
		"ARK_GITHUB_API_URL":        "https://github.example.com/api/v3/",
		"ARK_UPDATER_URL":           "http://127.0.0.1:9000/",
		"ARK_UPDATER_TOKEN":         testSecretKey,
	}))
	require.NoError(t, err)

	assert.Equal(t, 90*time.Minute, cfg.UpdateCheckInterval)
	assert.Equal(t, "ada/ark.fork", cfg.GitHubRepo)
	assert.Equal(t, "github_pat_secret", cfg.GitHubToken.Reveal())
	assert.Equal(t, "https://github.example.com/api/v3", cfg.GitHubAPIURL)
	assert.Equal(t, "http://127.0.0.1:9000", cfg.UpdaterURL)
	assert.Equal(t, testSecretKey, cfg.UpdaterToken.Reveal())
	assert.NotContains(t, fmt.Sprintf("%+v", cfg), "github_pat_secret")

	cfg, err = config.Load(env(map[string]string{"ARK_UPDATE_CHECK_INTERVAL": "0"}))
	require.NoError(t, err)
	assert.Zero(t, cfg.UpdateCheckInterval)
}

// Docker Compose passes a variable that is not set on as an empty one.
func TestLoadTreatsEmptyAsUnset(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(env(map[string]string{
		"ARK_LISTEN_ADDR": "", "ARK_TRUSTED_PROXIES": " ", "ARK_LOG_LEVEL": "", "ARK_PUBLIC_URL": "",
	}))
	require.NoError(t, err)

	assert.Equal(t, ":8080", cfg.ListenAddr)
	assert.Len(t, cfg.TrustedProxies, 3)
}

// The password goes once the account exists. That must not keep the server from starting.
func TestLoadTakesAnAdminWithoutPassword(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(env(map[string]string{"ARK_ADMIN_EMAIL": "ada@example.com", "ARK_ADMIN_PASSWORD": ""}))
	require.NoError(t, err)
	assert.Equal(t, "ada@example.com", cfg.AdminEmail)
}

func TestLoadOverrides(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(env(map[string]string{
		"ARK_LISTEN_ADDR":     "0.0.0.0:9000",
		"ARK_ADMIN_ADDR":      ":9191",
		"ARK_PUBLIC_URL":      "https://Ark.Example.com/",
		"ARK_LOG_LEVEL":       "DEBUG",
		"ARK_LOG_FORMAT":      "text",
		"ARK_OTEL_ENDPOINT":   "http://collector:4318",
		"ARK_PYROSCOPE_URL":   "http://pyroscope:4040",
		"ARK_TRUSTED_PROXIES": "10.1.2.3/8, 192.0.2.1\t2001:db8::/32",
		"ARK_TUNNEL_PROXIES":  "100.100.0.5 fd7a:115c:a1e0::5,::ffff:100.100.0.6",
		"ARK_CONNECTOR_PROXY": "http://tailscale:1055",
	}))
	require.NoError(t, err)

	assert.Equal(t, "0.0.0.0:9000", cfg.ListenAddr)
	assert.Equal(t, ":9191", cfg.AdminAddr)
	assert.Equal(t, "https://ark.example.com", cfg.PublicURL)
	assert.Equal(t, logging.LevelDebug, cfg.LogLevel)
	assert.Equal(t, logging.FormatText, cfg.LogFormat)
	assert.Equal(t, "http://collector:4318", cfg.OTelEndpoint)
	assert.Equal(t, "http://pyroscope:4040", cfg.PyroscopeURL)
	assert.Equal(t, prefixes("10.0.0.0/8", "192.0.2.1/32", "2001:db8::/32"), cfg.TrustedProxies)
	assert.Equal(t, prefixes("100.100.0.5/32", "fd7a:115c:a1e0::5/128", "100.100.0.6/32"), cfg.TunnelProxies)
	assert.Equal(t, "http://tailscale:1055", cfg.ConnectorProxy.String())
}

func TestLoadRejects(t *testing.T) {
	t.Parallel()

	tests := map[string]struct{ name, value string }{
		"no database":              {"ARK_DATABASE_URL", ""},
		"another database":         {"ARK_DATABASE_URL", "mysql://localhost/ark"},
		"database without host":    {"ARK_DATABASE_URL", "postgres:///ark"},
		"no secret key":            {"ARK_SECRET_KEY", ""},
		"short secret key":         {"ARK_SECRET_KEY", "short"},
		"address without port":     {"ARK_LISTEN_ADDR", "localhost"},
		"port out of range":        {"ARK_LISTEN_ADDR", ":99999"},
		"admin address":            {"ARK_ADMIN_ADDR", "nope"},
		"public URL scheme":        {"ARK_PUBLIC_URL", "ftp://ark.example.com"},
		"public URL without host":  {"ARK_PUBLIC_URL", "https://"},
		"public URL with path":     {"ARK_PUBLIC_URL", "https://ark.example.com/app"},
		"public URL with password": {"ARK_PUBLIC_URL", "https://user:pass@ark.example.com"},
		"log level":                {"ARK_LOG_LEVEL", "loud"},
		"log format":               {"ARK_LOG_FORMAT", "xml"},
		"collector":                {"ARK_OTEL_ENDPOINT", "collector:4318"},
		"pyroscope":                {"ARK_PYROSCOPE_URL", "pyroscope"},
		"connector proxy":          {"ARK_CONNECTOR_PROXY", "tailscale:1055"},
		"proxy name":               {"ARK_TRUSTED_PROXIES", "proxy.example.com"},
		"proxy range":              {"ARK_TRUSTED_PROXIES", "10.0.0.0/33"},
		"every IPv4 proxy":         {"ARK_TRUSTED_PROXIES", "0.0.0.0/0"},
		"every IPv6 proxy":         {"ARK_TRUSTED_PROXIES", "127.0.0.1, ::/0"},
		"mixed range":              {"ARK_TRUSTED_PROXIES", "::ffff:0:0/90"},
		"every tunnel":             {"ARK_TUNNEL_PROXIES", "0.0.0.0/0"},
		"password without admin":   {"ARK_ADMIN_PASSWORD", "correct horse battery"},
		"tunnel with zone":         {"ARK_TUNNEL_PROXIES", "fe80::1%eth0"},
		"interval without unit":    {"ARK_UPDATE_CHECK_INTERVAL", "6"},
		"interval too short":       {"ARK_UPDATE_CHECK_INTERVAL", "1m"},
		"negative interval":        {"ARK_UPDATE_CHECK_INTERVAL", "-6h"},
		"repository URL":           {"ARK_GITHUB_REPO", "https://github.com/lein3000zzz/the-ark"},
		"repository path":          {"ARK_GITHUB_REPO", "ada/.."},
		"GitHub address":           {"ARK_GITHUB_API_URL", "api.github.com"},
		"GitHub token":             {"ARK_GITHUB_TOKEN", "two words"},
		"updater address":          {"ARK_UPDATER_URL", "updater:8080"},
		"short updater token":      {"ARK_UPDATER_TOKEN", "short"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := config.Load(env(map[string]string{test.name: test.value}))
			require.ErrorContains(t, err, test.name)
		})
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := config.Load(func(string) string { return "" })
	require.ErrorContains(t, err, "ARK_DATABASE_URL")
	require.ErrorContains(t, err, "ARK_SECRET_KEY")
}

func TestSecretsStayOutOfOutput(t *testing.T) {
	t.Parallel()

	const adminPassword = " correct horse battery "

	cfg, err := config.Load(env(map[string]string{
		"ARK_ADMIN_EMAIL": "ada@example.com", "ARK_ADMIN_PASSWORD": adminPassword,
	}))
	require.NoError(t, err)
	assert.Equal(t, adminPassword, cfg.AdminPassword.Reveal(), "spaces are part of a password")

	encoded, err := json.Marshal(cfg)
	require.NoError(t, err)

	for _, printed := range []string{fmt.Sprintf("%v %+v %#v %s", cfg, cfg, cfg, cfg.SecretKey), string(encoded)} {
		assert.NotContains(t, printed, "hunter2")
		assert.NotContains(t, printed, testSecretKey)
		assert.NotContains(t, printed, "correct horse")
	}

	_, err = config.Load(env(map[string]string{"ARK_DATABASE_URL": "postgres://ark:hunter2@bad host/ark"}))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2", "the error repeats the password")
}
