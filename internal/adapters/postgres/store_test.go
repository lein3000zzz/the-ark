package postgres_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/core/services/backup"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/storetest"
)

// openEmpty makes a database of its own for the test, with the schema and nothing in it.
func openEmpty(t *testing.T) *postgres.DB {
	t.Helper()

	db := openBare(t)

	_, err := db.Migrate(t.Context())
	require.NoError(t, err)

	return db
}

// openBare makes a database of its own for the test, without a schema.
func openBare(t *testing.T) *postgres.DB {
	t.Helper()

	server := os.Getenv("ARK_TEST_DATABASE_URL")
	if server == "" {
		t.Skip("ARK_TEST_DATABASE_URL is not set")
	}

	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin := func(ctx context.Context, statement string) {
		conn, err := pgx.Connect(ctx, server)
		require.NoError(t, err)

		defer func() { _ = conn.Close(ctx) }()

		_, err = conn.Exec(ctx, statement)
		require.NoError(t, err)
	}

	admin(t.Context(), "CREATE DATABASE "+name)
	t.Cleanup(func() { admin(context.WithoutCancel(t.Context()), "DROP DATABASE "+name+" WITH (FORCE)") })

	address, err := url.Parse(server)
	require.NoError(t, err)

	address.Path = "/" + name

	db, err := postgres.Connect(t.Context(), address.String())
	require.NoError(t, err)
	t.Cleanup(db.Close)

	return db
}

func TestStore(t *testing.T) {
	t.Parallel()

	storetest.Run(t, func(t *testing.T) ports.Store {
		t.Helper()

		return openEmpty(t).Store()
	})
}

func newAuth(t *testing.T, store ports.Store, mailbox *memstore.Mailbox) *auth.Service {
	t.Helper()

	service, err := auth.New(auth.Options{
		Store: store, Mailer: mailbox, Log: logging.Noop(), CodeKey: []byte("a key for tests"),
		HashCost: auth.HashCost{MemoryKiB: 8, Passes: 1, Threads: 1},
	})
	require.NoError(t, err)

	return service
}

const (
	email    = "ada@example.com"
	password = "correct horse battery"
)

// Each goroutine has a service of its own, as separate servers on one database would.
func TestSetupRace(t *testing.T) {
	t.Parallel()

	store := openEmpty(t).Store()

	var (
		group sync.WaitGroup
		won   atomic.Int32
	)

	for i := range 8 {
		service := newAuth(t, store, &memstore.Mailbox{})

		group.Go(func() {
			_, err := service.Setup(t.Context(), domain.Client{}, auth.NewAccount{
				Email: fmt.Sprintf("user%d@example.com", i), DisplayName: "User", Password: password,
			})
			if err == nil {
				won.Add(1)
			} else {
				assert.ErrorIs(t, err, domain.ErrSetupDone)
			}
		})
	}

	group.Wait()
	assert.EqualValues(t, 1, won.Load())
}

// One recovery code, sent for several sign-ins at the same time, completes one of them.
func TestRecoveryCodeRace(t *testing.T) {
	t.Parallel()

	const contenders = 6

	ctx, store := t.Context(), openEmpty(t).Store()
	service := newAuth(t, store, &memstore.Mailbox{})

	setup, err := service.Setup(ctx, domain.Client{}, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
	require.NoError(t, err)

	tokens := make([]string, contenders)

	for i := range tokens {
		result, err := service.Login(ctx, domain.Client{}, auth.Credentials{Email: email, Password: password})
		require.NoError(t, err)

		tokens[i] = result.Challenge.Token.Value
	}

	var (
		group sync.WaitGroup
		won   atomic.Int32
	)

	for _, token := range tokens {
		group.Go(func() {
			_, err := service.VerifyCode(ctx, domain.Client{}, token, setup.RecoveryCodes[0], false)
			if err == nil {
				won.Add(1)
			} else {
				assert.ErrorIs(t, err, domain.ErrWrongCode)
			}
		})
	}

	group.Wait()
	assert.EqualValues(t, 1, won.Load())
}

// Signing out, revoking and signing in all touch the account and what belongs to it. If they
// locked those in different orders, some would fail with a deadlock.
func TestNoDeadlocks(t *testing.T) {
	t.Parallel()

	ctx, store := t.Context(), openEmpty(t).Store()
	service := newAuth(t, store, &memstore.Mailbox{})

	setup, err := service.Setup(ctx, domain.Client{}, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
	require.NoError(t, err)

	who, err := service.Authenticate(ctx, domain.Client{}, setup.Session.Value)
	require.NoError(t, err)

	off, current, next := false, password, "a new and longer password"
	_, err = service.UpdateSecurity(ctx, domain.Client{}, who.User.ID, auth.SecurityPatch{Email2FAEnabled: &off})
	require.NoError(t, err)

	for range 40 {
		login, err := service.Login(ctx, domain.Client{}, auth.Credentials{Email: email, Password: current})
		require.NoError(t, err)

		other, err := service.Authenticate(ctx, domain.Client{}, login.Session.Value)
		require.NoError(t, err)

		who, err = service.Authenticate(ctx, domain.Client{}, setup.Session.Value)
		require.NoError(t, err)

		var group sync.WaitGroup

		group.Go(func() { assert.NoError(t, service.ChangePassword(ctx, domain.Client{}, who, current, next)) })
		group.Go(func() { assert.NoError(t, service.Logout(ctx, domain.Client{}, other)) })
		group.Go(func() {
			err := service.RevokeSession(ctx, domain.Client{}, who.User.ID, other.Session.ID)
			if err != nil {
				assert.ErrorIs(t, err, domain.ErrNotFound)
			}
		})
		group.Wait()

		current, next = next, current
	}
}

// The whole of it once, on the real database.
func TestSignInOnTheDatabase(t *testing.T) {
	t.Parallel()

	ctx, db, mailbox := t.Context(), openEmpty(t), &memstore.Mailbox{}
	store := db.Store()
	service := newAuth(t, store, mailbox)
	client := domain.Client{IP: "203.0.113.9", UserAgent: "bad\x00\xffagent", ViaCloudflare: true}

	setup, err := service.Setup(ctx, client, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
	require.NoError(t, err)

	who, err := service.Authenticate(ctx, client, setup.Session.Value)
	require.NoError(t, err)

	mailbox.Connect(nil)

	login, err := service.Login(ctx, client, auth.Credentials{Email: email, Password: password})
	require.NoError(t, err)

	_, err = service.ResendCode(ctx, client, login.Challenge.Token.Value)
	require.NoError(t, err)

	verified, err := service.VerifyCode(ctx, client, login.Challenge.Token.Value, mailbox.LastCode(), true)
	require.NoError(t, err)

	login, err = service.Login(ctx, client,
		auth.Credentials{Email: email, Password: password, DeviceToken: verified.Device.Value})
	require.NoError(t, err)
	require.NotNil(t, login.Session)

	require.NoError(t, service.ChangePassword(ctx, client, who, password, "a new and longer password"))

	_, err = service.Authenticate(ctx, client, login.Session.Value)
	require.ErrorIs(t, err, domain.ErrSignedOut)

	secrets, err := vault.New("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)

	settings := mail.NewSettings(store, secrets)
	_, err = mail.New(store, settings, mailbox, "").Update(ctx, client, who.User.ID, domain.MailSettings{
		Host: "mail.example.com", Port: 587, Security: domain.MailSTARTTLS, Username: "ark", FromAddress: "ark@example.com",
	}, "smtp-hunter2")
	require.NoError(t, err)

	dashboard := newDashboard(t, store, secrets)
	files := backup.New(backup.Options{
		Store: store, Mail: settings, Bookmarks: dashboard.bookmarks, Widgets: dashboard.widgets,
		Connectors: dashboard.connectors,
	})
	file, err := files.Export(ctx, who.User)
	require.NoError(t, err)
	assert.NotContains(t, string(file), "smtp-hunter2")

	_, err = files.Import(ctx, client, who.User, file)
	require.NoError(t, err)

	// A file that fails half way leaves nothing behind.
	broken := strings.Replace(string(file), "mail.example.com", "other.example.com", 1)
	broken = strings.Replace(broken, "trusted_device_days: 30", "trusted_device_days: 300", 1)
	_, err = files.Import(ctx, client, who.User, []byte(broken))
	require.Error(t, err)

	server, err := settings.MailServer(ctx)
	require.NoError(t, err)
	assert.Equal(t, "mail.example.com", server.Host)
	assert.Equal(t, "smtp-hunter2", server.Password)

	entries, _, err := service.AuditPage(ctx, 0, 100)
	require.NoError(t, err)

	actions := make([]string, len(entries))
	for i, entry := range entries {
		actions[i] = entry.Action

		assert.WithinDuration(t, time.Now(), entry.CreatedAt, time.Minute)
	}

	assert.Equal(t, []string{
		domain.AuditImported, domain.AuditMailUpdated, domain.AuditPasswordChanged,
		domain.AuditLoginTrustedDevice, domain.AuditLogin2FA, domain.AuditSetup,
	}, actions)
}
