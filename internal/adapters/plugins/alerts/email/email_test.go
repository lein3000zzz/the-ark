package email_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/email"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

var none = json.RawMessage(`{}`)

// mailbox keeps what was sent, and fails for some addresses.
type mailbox struct {
	fail  map[string]error
	mails []ports.Mail
}

func (m *mailbox) SetUp(context.Context) (bool, error) { return true, nil }

func (m *mailbox) Send(_ context.Context, mail ports.Mail) error {
	if err := m.fail[mail.To]; err != nil {
		return err
	}

	m.mails = append(m.mails, mail)

	return nil
}

type admins struct {
	emails []string
	err    error
}

func (a admins) Admins(context.Context) ([]domain.User, error) {
	users := make([]domain.User, 0, len(a.emails))
	for _, address := range a.emails {
		users = append(users, domain.User{Email: address})
	}

	return users, a.err
}

func message() domain.AlertMessage {
	at := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)

	return domain.AlertMessage{
		Event: domain.AlertFire, Severity: domain.SeverityCritical, Title: "pve-2 is offline", At: at,
		Items: []domain.AlertItem{{Event: domain.AlertFire, Severity: domain.SeverityCritical, Title: "pve-2 is <offline>", StartedAt: at}},
	}
}

func TestManifest(t *testing.T) {
	t.Parallel()

	manifest, err := email.New(nil, nil).Manifest().Normalize()
	require.NoError(t, err)
	assert.Equal(t, "email", manifest.ID)
	assert.Equal(t, domain.PluginAlertChannel, manifest.Category)
	assert.True(t, manifest.Has(domain.CapabilityAlertSend))
	assert.Nil(t, manifest.NavItem)
	assert.Empty(t, manifest.SecretSchema)
}

func TestValidate(t *testing.T) {
	t.Parallel()

	channel := email.New(nil, nil)

	for _, good := range []string{
		`{}`, `{"to":""}`, `{"to":" Ada@Example.com ","subject_prefix":""}`, `{"subject_prefix":"` + strings.Repeat("ü", 40) + `"}`,
	} {
		require.NoError(t, channel.ValidateConfig(json.RawMessage(good)), good)
	}

	for bad, want := range map[string]string{
		`{"to":"ada"}`:                          "to: ",
		`{"to":"Ada <ada@example.com>"}`:        "to: ",
		`{"to":"a@example.com, b@example.com"}`: "to: ",
		`{"to":7}`:                              `"to"`,
		`{"subject_prefix":"a\nBcc: b"}`:        "subject_prefix",
		`{"password":"hunter2"}`:                `no field "password"`,
		`[]`:                                    "object",
		`{"subject_prefix":"` + strings.Repeat("a", 41) + `"}`: "40",
	} {
		var invalid *domain.InvalidError

		err := channel.ValidateConfig(json.RawMessage(bad))
		require.ErrorAs(t, err, &invalid, bad)
		assert.Contains(t, invalid.Reason, want)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, channel.ValidateSecret(none))

	for _, bad := range []string{`{"password":"hunter2"}`, `null`, ` null `, `[]`, ``, `{} {}`} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, channel.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
	}
}

func TestSendGoesToWhoIsNamed(t *testing.T) {
	t.Parallel()

	for config, want := range map[string]struct {
		to      []string
		subject string
	}{
		`{}`: {[]string{"ada@example.com", "grace@example.com"}, "[The Ark] pve-2 is offline"},
		`{"to":"Ops@example.com","subject_prefix":" Home: "}`: {[]string{"ops@example.com"}, "Home: pve-2 is offline"},
		`{"to":"ops@example.com","subject_prefix":""}`:        {[]string{"ops@example.com"}, "pve-2 is offline"},
	} {
		box := &mailbox{}

		refs, err := email.New(box, admins{emails: []string{"ada@example.com", "grace@example.com"}}).
			Send(t.Context(), json.RawMessage(config), none, message())
		require.NoError(t, err)
		assert.Empty(t, refs)
		require.Len(t, box.mails, len(want.to))

		for i, mail := range box.mails {
			assert.Equal(t, want.to[i], mail.To)
			assert.Equal(t, want.subject, mail.Subject)
			assert.Contains(t, mail.Text, "pve-2 is <offline>")
			assert.Contains(t, mail.HTML, "pve-2 is &lt;offline&gt;")
		}
	}
}

func TestSendFailsOnlyIfNobodyGotIt(t *testing.T) {
	t.Parallel()

	refused := domain.Invalid("the recipient is not an email address")
	down := fmt.Errorf("%w: connection refused", domain.ErrMailFailed)
	box := &mailbox{fail: map[string]error{"ada@example.com": refused}}
	channel := email.New(box, admins{emails: []string{"ada@example.com", "grace@example.com"}})

	_, err := channel.Send(t.Context(), none, none, message())
	require.NoError(t, err)
	require.Len(t, box.mails, 1)
	assert.Equal(t, "grace@example.com", box.mails[0].To)

	result, err := channel.Test(t.Context(), none, none)
	require.NoError(t, err)
	assert.Equal(t, "Sent to grace@example.com, but not to ada@example.com", result.Message)

	box.fail["grace@example.com"] = down
	_, err = channel.Send(t.Context(), none, none, message())
	require.ErrorIs(t, err, domain.ErrMailFailed)

	var invalid *domain.InvalidError

	assert.NotErrorAs(t, err, &invalid, "it is of use to try again")
}

func TestSendWithoutAMailServerOrAdmins(t *testing.T) {
	t.Parallel()

	box := &mailbox{fail: map[string]error{"ada@example.com": domain.ErrMailNotSetUp}}

	_, err := email.New(box, admins{emails: []string{"ada@example.com"}}).Send(t.Context(), none, none, message())
	require.ErrorIs(t, err, domain.ErrMailNotSetUp)

	_, err = email.New(box, admins{emails: []string{"ada@example.com"}}).Test(t.Context(), none, none)
	require.ErrorIs(t, err, domain.ErrMailNotSetUp)

	var invalid *domain.InvalidError

	_, err = email.New(box, admins{}).Send(t.Context(), none, none, message())
	require.ErrorAs(t, err, &invalid)

	broken := errors.New("no database")
	_, err = email.New(box, admins{err: broken}).Send(t.Context(), none, none, message())
	require.ErrorIs(t, err, broken)
}

func TestTestSendsAMail(t *testing.T) {
	t.Parallel()

	box := &mailbox{}

	result, err := email.New(box, admins{}).Test(t.Context(), json.RawMessage(`{"to":"ops@example.com"}`), none)
	require.NoError(t, err)
	assert.Equal(t, "Sent to ops@example.com", result.Message)
	require.Len(t, box.mails, 1)
	assert.Equal(t, "[The Ark] Test alert", box.mails[0].Subject)
	assert.Contains(t, box.mails[0].Text, "This is a test.")
}
