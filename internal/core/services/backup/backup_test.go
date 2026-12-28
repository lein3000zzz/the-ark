package backup_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/backup"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	secretKey    = "0123456789abcdef0123456789abcdef"
	mailPassword = "smtp-hunter2"
)

const connectorToken = "pve-token-hunter2"

type fixture struct {
	*backup.Service

	store      *memstore.Store
	mail       *mail.Settings
	hub        *events.Hub
	bookmarks  *bookmarks.Service
	widgets    *widgets.Service
	connectors *telemetry.Connectors
	embeds     *embeds.Service
	user       domain.User
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	secrets, err := vault.New(secretKey)
	require.NoError(t, err)

	store := memstore.New()
	settings := mail.NewSettings(store, secrets)

	user, err := store.CreateUser(t.Context(), domain.User{
		ID: uuid.New(), Email: "ada@example.com", PasswordHash: "$argon2id$secret-hash", Security: domain.DefaultSecurity(),
	})
	require.NoError(t, err)

	require.NoError(t, store.InTx(t.Context(), func(tx ports.Store) error {
		_, err := settings.Save(t.Context(), tx, domain.MailSettings{
			Host: "mail.example.com", Port: 587, Security: domain.MailSTARTTLS, Username: "ark",
			FromAddress: "ark@example.com", FromName: "The Ark",
		}, mail.PasswordChange{New: mailPassword})

		return err
	}))

	registry, err := ports.NewPluginRegistry(memstore.NewDriver("proxmox"))
	require.NoError(t, err)

	hub := events.New()
	f := &fixture{
		store: store, mail: settings, hub: hub, user: user,
		bookmarks: bookmarks.New(bookmarks.Options{Store: store, Events: hub}),
		widgets:   widgets.New(store, registry, hub),
		connectors: telemetry.NewConnectors(telemetry.Options{
			Store: store, Vault: secrets, Registry: registry, Events: hub, Log: logging.Noop(),
		}),
		embeds: embeds.New(embeds.Options{Store: store, Events: hub, Registry: registry, Log: logging.Noop()}),
	}
	f.Service = backup.New(backup.Options{
		Store: store, Mail: settings, Bookmarks: f.bookmarks, Widgets: f.widgets, Connectors: f.connectors,
		Embeds:       f.embeds,
		Installation: domain.Installation{Name: "The Ark", Version: "1.2.3"},
	})

	return f
}

func (f *fixture) apply(t *testing.T, file string) (backup.Imported, error) {
	t.Helper()

	return f.Import(t.Context(), domain.Client{}, f.user, []byte(file))
}

func TestExportHoldsNoSecrets(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	raw, err := f.Export(t.Context(), f.user)
	require.NoError(t, err)

	file := string(raw)
	assert.Contains(t, file, "host: mail.example.com")
	assert.Contains(t, file, "email_2fa_enabled: true")
	assert.Contains(t, file, "trusted_device_days: 30")
	assert.Contains(t, file, "app_version: 1.2.3")

	stored, err := f.store.Setting(t.Context(), "mail.smtp")
	require.NoError(t, err)
	require.Contains(t, string(stored), `"v1:`)

	for _, secret := range []string{mailPassword, "v1:", secretKey, "argon2id", "secret-hash", f.user.Email, f.user.ID.String()} {
		assert.NotContains(t, file, secret)
	}

	_, settings, _ := strings.Cut(file, "\n")
	assert.NotContains(t, settings, "password")
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)

	file, err := from.Export(t.Context(), from.user)
	require.NoError(t, err)

	result, err := to.apply(t, string(file))
	require.NoError(t, err)
	assert.Equal(t, []string{"mail", "security"}, result.Sections)
	assert.False(t, result.MailPasswordNeeded, "the same server keeps its password")

	server, err := to.mail.MailServer(t.Context())
	require.NoError(t, err)
	assert.Equal(t, mailPassword, server.Password)

	entries, err := to.store.AuditPage(t.Context(), 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, domain.AuditImported, entries[0].Action)
}

func TestImportOfPart(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	result, err := f.apply(t, "version: 1\nsecurity:\n  tailnet_fast_path_enabled: true\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"security"}, result.Sections)

	user, err := f.store.User(t.Context(), f.user.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.SecuritySettings{
		Email2FAEnabled: true, TailnetFastPathEnabled: true, TrustedDeviceDays: 30,
	}, user.Security)
}

func TestImportOfOneMailField(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	_, err := f.apply(t, "version: 1\nmail:\n  from_name: Another name\n")
	require.NoError(t, err)

	server, err := f.mail.MailServer(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.MailServer{
		MailSettings: domain.MailSettings{
			Host: "mail.example.com", Port: 587, Security: domain.MailSTARTTLS, Username: "ark",
			FromAddress: "ark@example.com", FromName: "Another name",
		},
		Password: mailPassword,
	}, server)
}

// A file from elsewhere must not send the saved password to a server it names.
func TestImportOfAnotherServerDropsThePassword(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	result, err := f.apply(t, `version: 1
mail:
  host: mail.evil.example
  port: 587
  security: none
  username: ark
  from_address: ark@example.com
  from_name: The Ark
`)
	require.NoError(t, err)
	assert.True(t, result.MailPasswordNeeded)

	server, err := f.mail.MailServer(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "mail.evil.example", server.Host)
	assert.Empty(t, server.Password)
}

func TestImportRejects(t *testing.T) {
	t.Parallel()

	const goodMail = "mail:\n  host: new.example.com\n  port: 25\n  security: tls\n  from_address: a@example.com\n"

	for name, test := range map[string]struct{ file, reason string }{
		"nothing":          {"", "empty"},
		"not YAML":         {"version: [", "not valid"},
		"no version":       {goodMail, "version: 1"},
		"another version":  {"version: 2\n" + goodMail, "version: 1"},
		"no settings":      {"version: 1\n", "no settings"},
		"two documents":    {"version: 1\n" + goodMail + "---\nversion: 1\n", "one document"},
		"a password":       {"version: 1\n" + goodMail + "  password: hunter2\n", "field password not found"},
		"an unknown field": {"version: 1\nusers: []\n", "field users not found"},
		"a bad port":       {"version: 1\n" + strings.Replace(goodMail, "25", "99999", 1), "port"},
		"a wrong type":     {"version: 1\n" + strings.Replace(goodMail, "25", "many", 1), "line 4"},
		"too large":        {"version: 1\n#" + strings.Repeat("x", backup.MaxSize), "larger"},
		"a script as a link": {
			"version: 1\n" + goodMail + "bookmarks:\n  - title: Evil\n    url: javascript:alert(1)\n", `bookmark "Evil"`,
		},
		"an unknown widget": {"version: 1\n" + goodMail + "widgets:\n  - kind: clock\n    title: x\n", "clock"},
		"a connector's secret": {
			"version: 1\n" + goodMail + "connectors:\n  - kind: proxmox\n    name: x\n    secret: {token: x}\n",
			"field secret not found",
		},
		"a credential in a config": {
			"version: 1\n" + goodMail + "connectors:\n  - kind: proxmox\n    name: x\n    config: {token: x}\n",
			"not in its config",
		},
		"a connector without a driver": {
			"version: 1\n" + goodMail + "connectors:\n  - kind: grafana\n    name: x\n", `connector "x"`,
		},
		// The mail settings before it are good, and must not be kept.
		"bad days after good mail": {"version: 1\n" + goodMail + "security:\n  trusted_device_days: 1000\n", "1 to 90"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)

			var invalid *domain.InvalidError

			_, err := f.apply(t, test.file)
			require.ErrorAs(t, err, &invalid)
			assert.Contains(t, invalid.Reason, test.reason)
			assert.NotContains(t, invalid.Reason, "backup.", "no names of Go types")

			server, err := f.mail.MailServer(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "mail.example.com", server.Host, "nothing is applied")

			entries, err := f.store.AuditPage(t.Context(), 0, 10)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}
