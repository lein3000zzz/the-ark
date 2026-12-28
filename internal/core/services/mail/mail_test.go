package mail_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	secretKey = "0123456789abcdef0123456789abcdef"
	password  = "smtp-hunter2"
)

func settings() domain.MailSettings {
	return domain.MailSettings{
		Host: "mail.example.com", Port: 587, Security: domain.MailSTARTTLS, Username: "ark",
		FromAddress: "ark@example.com", FromName: "The Ark",
	}
}

func newSettings(t *testing.T, store *memstore.Store, key string) *mail.Settings {
	t.Helper()

	secrets, err := vault.New(key)
	require.NoError(t, err)

	return mail.NewSettings(store, secrets)
}

func TestPasswordIsKeptEncrypted(t *testing.T) {
	t.Parallel()

	ctx, store := t.Context(), memstore.New()
	saved := newSettings(t, store, secretKey)
	service := mail.New(store, saved, &memstore.Mailbox{}, "https://ark.example.com")

	view, err := service.Get(ctx)
	require.NoError(t, err)
	assert.False(t, view.Configured)

	_, err = saved.MailServer(ctx)
	require.ErrorIs(t, err, domain.ErrMailNotSetUp)

	view, err = service.Update(ctx, domain.Client{}, uuid.New(), settings(), password)
	require.NoError(t, err)
	assert.True(t, view.Configured)
	assert.True(t, view.HasPassword)
	assert.NotContains(t, fmt.Sprintf("%+v", view), password)

	raw, err := store.Setting(ctx, "mail.smtp")
	require.NoError(t, err)
	assert.NotContains(t, string(raw), password)
	assert.Contains(t, string(raw), `"password":"v1:`)

	// An empty password keeps the saved one.
	changed := settings()
	changed.FromName = "Ark"
	view, err = service.Update(ctx, domain.Client{}, uuid.New(), changed, "")
	require.NoError(t, err)
	assert.True(t, view.HasPassword)

	server, err := saved.MailServer(ctx)
	require.NoError(t, err)
	assert.Equal(t, password, server.Password)
	assert.Equal(t, "Ark", server.FromName)

	_, err = newSettings(t, store, secretKey+"x").MailServer(ctx)
	require.ErrorIs(t, err, domain.ErrMailPasswordUnreadable)

	entries, err := store.AuditPage(ctx, 0, 10)
	require.NoError(t, err)
	assert.Len(t, entries, 2)
	assert.NotContains(t, fmt.Sprintf("%+v", entries), password)
	assert.NotContains(t, fmt.Sprintf("%+v", entries), "v1:")

	// Without a user there is nothing to sign in with.
	changed.Username = ""
	view, err = service.Update(ctx, domain.Client{}, uuid.New(), changed, "")
	require.NoError(t, err)
	assert.False(t, view.HasPassword)
}

func TestPasswordNeedsAUser(t *testing.T) {
	t.Parallel()

	store := memstore.New()
	anonymous := settings()
	anonymous.Username = ""

	var invalid *domain.InvalidError

	_, err := mail.New(store, newSettings(t, store, secretKey), &memstore.Mailbox{}, "").
		Update(t.Context(), domain.Client{}, uuid.New(), anonymous, password)
	require.ErrorAs(t, err, &invalid)
}

func TestNamesAreCountedInCharacters(t *testing.T) {
	t.Parallel()

	named := settings()
	named.FromName = strings.Repeat("ж", domain.MaxNameLength)
	_, err := named.Normalize()
	require.NoError(t, err)

	named.FromName += "ж"
	_, err = named.Normalize()
	require.Error(t, err)
}

func TestInvalidSettings(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*domain.MailSettings){
		"no host":         func(s *domain.MailSettings) { s.Host = "" },
		"host with port":  func(s *domain.MailSettings) { s.Host = "mail.example.com:587" },
		"host is a path":  func(s *domain.MailSettings) { s.Host = "unix:///run/mail" },
		"no port":         func(s *domain.MailSettings) { s.Port = 0 },
		"port too high":   func(s *domain.MailSettings) { s.Port = 65536 },
		"security":        func(s *domain.MailSettings) { s.Security = "maybe" },
		"no from":         func(s *domain.MailSettings) { s.FromAddress = "" },
		"name with lines": func(s *domain.MailSettings) { s.FromName = "a\r\nBcc: eve@example.com" },
		"user with lines": func(s *domain.MailSettings) { s.Username = "a\r\nb" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := memstore.New()
			service := mail.New(store, newSettings(t, store, secretKey), &memstore.Mailbox{}, "")
			changed := settings()
			change(&changed)

			var invalid *domain.InvalidError

			_, err := service.Update(t.Context(), domain.Client{}, uuid.New(), changed, password)
			require.ErrorAs(t, err, &invalid)

			entries, err := store.AuditPage(t.Context(), 0, 10)
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestTestMessage(t *testing.T) {
	t.Parallel()

	ctx, store, mailbox := t.Context(), memstore.New(), &memstore.Mailbox{}
	service := mail.New(store, newSettings(t, store, secretKey), mailbox, "https://ark.example.com")
	admin := domain.User{ID: uuid.New(), Email: "ada@example.com"}

	_, err := service.Test(ctx, domain.Client{}, admin, "")
	require.ErrorIs(t, err, domain.ErrMailNotSetUp)

	mailbox.Connect(nil)

	to, err := service.Test(ctx, domain.Client{}, admin, "")
	require.NoError(t, err)
	assert.Equal(t, admin.Email, to)

	to, err = service.Test(ctx, domain.Client{}, admin, "Grace@example.com")
	require.NoError(t, err)
	assert.Equal(t, "grace@example.com", to)

	var invalid *domain.InvalidError

	_, err = service.Test(ctx, domain.Client{}, admin, "nobody")
	require.ErrorAs(t, err, &invalid)

	require.Len(t, mailbox.Mails(), 2)
	assert.Contains(t, mailbox.Mails()[1].Text, "https://ark.example.com")
}
