package auth_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	email    = "ada@example.com"
	password = "correct horse battery"
)

// Clients that come in each way there is.
var (
	public  = domain.Client{IP: "203.0.113.9", UserAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0", ViaCloudflare: true}
	tailnet = domain.Client{IP: "100.64.0.7", UserAgent: "curl/8.0", DirectTailnet: true}
)

type clock struct{ offset atomic.Int64 }

func (c *clock) now() time.Time          { return time.Now().Add(time.Duration(c.offset.Load())) }
func (c *clock) advance(d time.Duration) { c.offset.Add(int64(d)) }

type fixture struct {
	*auth.Service

	store *memstore.Store
	mail  *memstore.Mailbox
	clock *clock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	f := &fixture{store: memstore.New(), mail: &memstore.Mailbox{}, clock: &clock{}}

	service, err := auth.New(auth.Options{
		Store:   f.store,
		Mailer:  f.mail,
		Log:     logging.Noop(),
		CodeKey: []byte("a key for tests"),
		// As little work as possible.
		HashCost: auth.HashCost{MemoryKiB: 8, Passes: 1, Threads: 1},
		Now:      f.clock.now,
	})
	require.NoError(t, err)

	f.Service = service

	return f
}

// setUp creates the account, with a mail server, and returns it with its recovery codes.
func (f *fixture) setUp(t *testing.T) (auth.Identity, []string) {
	t.Helper()

	f.mail.Connect(nil)

	result, err := f.Setup(t.Context(), public, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
	require.NoError(t, err)

	who, err := f.Authenticate(t.Context(), public, result.Session.Value)
	require.NoError(t, err)

	return who, result.RecoveryCodes
}

func (f *fixture) allow(t *testing.T, who auth.Identity, patch auth.SecurityPatch) {
	t.Helper()

	_, err := f.UpdateSecurity(t.Context(), tailnet, who.User.ID, patch)
	require.NoError(t, err)
}

func (f *fixture) login(t *testing.T, client domain.Client, device string) auth.LoginResult {
	t.Helper()

	result, err := f.Login(t.Context(), client, auth.Credentials{Email: email, Password: password, DeviceToken: device})
	require.NoError(t, err)

	return result
}

func (f *fixture) challenge(t *testing.T) string {
	t.Helper()

	result := f.login(t, public, "")
	require.NotNil(t, result.Challenge)

	return result.Challenge.Token.Value
}

func (f *fixture) lastAction(t *testing.T) string {
	t.Helper()

	page, err := f.store.AuditPage(t.Context(), 0, 1)
	require.NoError(t, err)
	require.NotEmpty(t, page)

	return page[0].Action
}

// wrongCode is a code that is not the given one.
func wrongCode(right string) string {
	if right == "000000" {
		return "000001"
	}

	return "000000"
}

func TestSetup(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, codes := f.setUp(t)

	assert.Equal(t, email, who.User.Email)
	assert.Equal(t, domain.RoleAdmin, who.User.Role)
	assert.Equal(t, domain.DefaultSecurity(), who.User.Security)
	assert.True(t, strings.HasPrefix(who.User.PasswordHash, "$argon2id$v=19$"))
	assert.Equal(t, domain.AuditSetup, f.lastAction(t))

	require.Len(t, codes, 10)

	seen := map[string]bool{}
	for _, code := range codes {
		assert.Regexp(t, `^[2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{4}$`, code)
		assert.False(t, seen[code])
		seen[code] = true
	}

	_, err := f.Setup(t.Context(), public, auth.NewAccount{Email: "eve@example.com", DisplayName: "Eve", Password: password})
	require.ErrorIs(t, err, domain.ErrSetupDone)
}

func TestSetupRejects(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for name, account := range map[string]auth.NewAccount{
		"no address":     {Email: "ada", DisplayName: "Ada", Password: password},
		"named address":  {Email: "Ada <ada@example.com>", DisplayName: "Ada", Password: password},
		"no name":        {Email: email, DisplayName: "  ", Password: password},
		"name in lines":  {Email: email, DisplayName: "A\nda", Password: password},
		"short password": {Email: email, DisplayName: "Ada", Password: "short"},
		"other encoding": {Email: email, DisplayName: "Ada", Password: "p\xe4ssword-long-enough"},
		"long password":  {Email: email, DisplayName: "Ada", Password: strings.Repeat("x", 257)},
	} {
		var invalid *domain.InvalidError

		_, err := f.Setup(t.Context(), public, account)
		require.ErrorAs(t, err, &invalid, name)
	}

	exists, err := f.store.HasUsers(t.Context())
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestSetupRace(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	var (
		group sync.WaitGroup
		won   atomic.Int32
	)

	for i := range 8 {
		group.Go(func() {
			_, err := f.Setup(t.Context(), public, auth.NewAccount{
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

func TestBootstrap(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	created, err := f.Bootstrap(t.Context(), " Ada@Example.com ", password)
	require.NoError(t, err)
	assert.True(t, created)

	created, err = f.Bootstrap(t.Context(), "eve@example.com", password)
	require.NoError(t, err)
	assert.False(t, created)

	// There is no mail and no recovery code yet. The command line makes a way in.
	result := f.login(t, public, "")
	require.NotNil(t, result.Challenge)
	assert.Equal(t, auth.MailProblemNotConfigured, result.Challenge.MailProblem)

	codes, err := f.Reset2FA(t.Context(), email, false)
	require.NoError(t, err)

	_, err = f.VerifyCode(t.Context(), public, f.challenge(t), codes[0], false)
	require.NoError(t, err)

	_, err = newFixture(t).Bootstrap(t.Context(), email, "short")
	require.Error(t, err)
}

func TestLoginWithWrongCredentials(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	for name, credentials := range map[string]auth.Credentials{
		"wrong password": {Email: email, Password: "wrong"},
		"no account":     {Email: "eve@example.com", Password: password},
		"no address":     {Email: "ada", Password: password},
		"huge password":  {Email: email, Password: strings.Repeat("x", 5000)},
	} {
		_, err := f.Login(t.Context(), public, credentials)
		require.ErrorIs(t, err, domain.ErrBadCredentials, name)
		assert.Equal(t, domain.ErrBadCredentials.Error(), err.Error(), "the answer does not say which")
		assert.Equal(t, domain.AuditLoginFailed, f.lastAction(t))
	}
}

func TestLoginIgnoresCaseOfAddress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	_, err := f.Login(t.Context(), public, auth.Credentials{Email: " ADA@example.com", Password: password})
	require.NoError(t, err)
}

// The fast path is for devices of the tailnet that connect by themselves, and for nobody
// else, whatever the account allows.
func TestTailnetFastPath(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		client  domain.Client
		enabled bool
		skipped bool
	}{
		"tailnet, on":  {client: tailnet, enabled: true, skipped: true},
		"tailnet, off": {client: tailnet},
		"public, on":   {client: public, enabled: true},
		"contradiction, Cloudflare": {
			client: domain.Client{IP: "100.64.0.7", DirectTailnet: true, ViaCloudflare: true}, enabled: true,
		},
		"contradiction, tunnel": {
			client: domain.Client{IP: "100.64.0.7", DirectTailnet: true, ViaTunnelProxy: true}, enabled: true,
		},
		"tailnet address alone": {client: domain.Client{IP: "100.64.0.7"}, enabled: true},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			who, _ := f.setUp(t)
			f.allow(t, who, auth.SecurityPatch{TailnetFastPathEnabled: &test.enabled})

			result := f.login(t, test.client, "")
			if !test.skipped {
				assert.Nil(t, result.Session)
				assert.NotNil(t, result.Challenge)

				return
			}

			require.NotNil(t, result.Session)
			assert.Nil(t, result.Challenge)
			assert.Equal(t, domain.AuditLoginTailnet, f.lastAction(t))
			assert.Empty(t, f.mail.Mails())
		})
	}
}

func TestLoginWithout2FA(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)
	off := false
	f.allow(t, who, auth.SecurityPatch{Email2FAEnabled: &off})

	require.NotNil(t, f.login(t, public, "").Session)
	assert.Equal(t, domain.AuditLogin, f.lastAction(t))
}

func TestLoginWithMailedCode(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	result := f.login(t, public, "")
	require.NotNil(t, result.Challenge)
	assert.True(t, result.Challenge.MailSent)
	assert.Equal(t, "a•••@example.com", result.Challenge.EmailHint)

	require.Len(t, f.mail.Mails(), 1)
	assert.Equal(t, email, f.mail.Mails()[0].To)

	code := f.mail.LastCode()
	require.Len(t, code, 6)

	token := result.Challenge.Token.Value

	_, err := f.VerifyCode(t.Context(), public, token, wrongCode(code), false)
	require.ErrorIs(t, err, domain.ErrWrongCode)

	verified, err := f.VerifyCode(t.Context(), public, token, " "+code[:3]+" "+code[3:], false)
	require.NoError(t, err)
	assert.Nil(t, verified.Device)
	assert.Equal(t, domain.AuditLogin2FA, f.lastAction(t))

	who, err := f.Authenticate(t.Context(), public, verified.Session.Value)
	require.NoError(t, err)
	assert.Equal(t, email, who.User.Email)

	_, err = f.VerifyCode(t.Context(), public, token, code, false)
	require.ErrorIs(t, err, domain.ErrChallengeOver, "a code works once")
}

func TestCodeBelongsToItsChallenge(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	first := f.challenge(t)
	firstCode := f.mail.LastCode()
	second := f.challenge(t)
	secondCode := f.mail.LastCode()

	if firstCode != secondCode {
		_, err := f.VerifyCode(t.Context(), public, second, firstCode, false)
		require.ErrorIs(t, err, domain.ErrWrongCode)
	}

	_, err := f.VerifyCode(t.Context(), public, first, firstCode, false)
	require.NoError(t, err)
}

func TestChallengeExpires(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)
	token := f.challenge(t)

	f.clock.advance(auth.ChallengeTTL)

	_, err := f.VerifyCode(t.Context(), public, token, f.mail.LastCode(), false)
	require.ErrorIs(t, err, domain.ErrChallengeOver)
}

func TestChallengeLocksAfterMaxAttempts(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, codes := f.setUp(t)
	token := f.challenge(t)
	code := f.mail.LastCode()

	for attempt := 1; attempt <= 5; attempt++ {
		_, err := f.VerifyCode(t.Context(), public, token, wrongCode(code), false)

		if attempt < 5 {
			require.ErrorIs(t, err, domain.ErrWrongCode, "attempt %d", attempt)
		} else {
			require.ErrorIs(t, err, domain.ErrChallengeOver)
		}
	}

	assert.Equal(t, domain.AuditLoginLocked, f.lastAction(t))

	// Neither the right code nor a recovery code nor another code opens it again.
	for _, answer := range []string{code, codes[0]} {
		_, err := f.VerifyCode(t.Context(), public, token, answer, false)
		require.ErrorIs(t, err, domain.ErrChallengeOver)
	}

	_, err := f.ResendCode(t.Context(), public, token)
	require.ErrorIs(t, err, domain.ErrChallengeOver)
}

func TestResendKeepsTheAttempts(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)
	token := f.challenge(t)
	old := f.mail.LastCode()

	for range 4 {
		_, err := f.VerifyCode(t.Context(), public, token, wrongCode(old), false)
		require.ErrorIs(t, err, domain.ErrWrongCode)
	}

	pending, err := f.ResendCode(t.Context(), public, token)
	require.NoError(t, err)
	assert.True(t, pending.MailSent)
	assert.Len(t, f.mail.Mails(), 2)

	_, err = f.VerifyCode(t.Context(), public, token, wrongCode(f.mail.LastCode()), false)
	require.ErrorIs(t, err, domain.ErrChallengeOver, "the fifth wrong code is still the last")
}

func TestResendReplacesTheCode(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)
	token := f.challenge(t)
	old := f.mail.LastCode()

	_, err := f.ResendCode(t.Context(), public, token)
	require.NoError(t, err)

	if fresh := f.mail.LastCode(); fresh != old {
		_, err = f.VerifyCode(t.Context(), public, token, old, false)
		require.ErrorIs(t, err, domain.ErrWrongCode)
	}

	_, err = f.VerifyCode(t.Context(), public, token, f.mail.LastCode(), false)
	require.NoError(t, err)
}

// Nobody has received such a code, so only a guess can be right.
func TestCodeThatWasNotSentDoesNotWork(t *testing.T) {
	t.Parallel()

	for name, connect := range map[string]bool{"mail not set up": false, "mail broken": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.setUp(t)

			// The mail server keeps the message and says that it failed.
			broken := &brokenMailer{Mailbox: &memstore.Mailbox{}, ready: connect}
			broken.Connect(nil)

			service, err := auth.New(auth.Options{
				Store: f.store, Mailer: broken, Log: logging.Noop(), CodeKey: []byte("a key for tests"),
				HashCost: auth.HashCost{MemoryKiB: 8, Passes: 1, Threads: 1},
			})
			require.NoError(t, err)

			result, err := service.Login(t.Context(), public, auth.Credentials{Email: email, Password: password})
			require.NoError(t, err)
			require.False(t, result.Challenge.MailSent)

			code := broken.LastCode()
			require.Len(t, code, 6)

			token := result.Challenge.Token.Value
			_, err = service.VerifyCode(t.Context(), public, token, code, false)
			require.ErrorIs(t, err, domain.ErrWrongCode)

			if connect {
				_, err = service.ResendCode(t.Context(), public, token)
				require.NoError(t, err)

				_, err = service.VerifyCode(t.Context(), public, token, broken.LastCode(), false)
				require.ErrorIs(t, err, domain.ErrWrongCode)
			}
		})
	}
}

type brokenMailer struct {
	*memstore.Mailbox

	ready bool
}

func (b *brokenMailer) SetUp(context.Context) (bool, error) { return b.ready, nil }

func (b *brokenMailer) Send(ctx context.Context, m ports.Mail) error {
	if err := b.Mailbox.Send(ctx, m); err != nil {
		return err
	}

	if !b.ready {
		return domain.ErrMailNotSetUp
	}

	return domain.ErrMailFailed
}

func TestRecoveryCodesWorkOnceWithoutMail(t *testing.T) {
	t.Parallel()

	for name, problem := range map[string]struct {
		connect error
		want    auth.MailProblem
	}{
		"mail not set up": {want: auth.MailProblemNotConfigured},
		"mail broken":     {connect: errors.New("535 bad password hunter2"), want: auth.MailProblemSendFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			if problem.connect != nil {
				f.mail.Connect(problem.connect)
			}

			setup, err := f.Setup(t.Context(), public, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
			require.NoError(t, err)

			result := f.login(t, public, "")
			require.NotNil(t, result.Challenge)
			assert.False(t, result.Challenge.MailSent)
			assert.Equal(t, problem.want, result.Challenge.MailProblem)

			// Typed without the dash and in small letters.
			code := strings.ToLower(strings.ReplaceAll(setup.RecoveryCodes[3], "-", ""))

			verified, err := f.VerifyCode(t.Context(), public, result.Challenge.Token.Value, code, false)
			require.NoError(t, err)
			assert.Equal(t, domain.AuditLoginRecoveryCode, f.lastAction(t))

			who, err := f.Authenticate(t.Context(), public, verified.Session.Value)
			require.NoError(t, err)

			left, err := f.RecoveryCodesLeft(t.Context(), who.User.ID)
			require.NoError(t, err)
			assert.Equal(t, 9, left)

			_, err = f.VerifyCode(t.Context(), public, f.challenge(t), setup.RecoveryCodes[3], false)
			require.ErrorIs(t, err, domain.ErrWrongCode, "it cannot be used again")

			_, err = f.VerifyCode(t.Context(), public, f.challenge(t), setup.RecoveryCodes[4], false)
			require.NoError(t, err, "the others still work")
		})
	}
}

func TestTrustedDevice(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)
	days := 7
	f.allow(t, who, auth.SecurityPatch{TrustedDeviceDays: &days})

	verified, err := f.VerifyCode(t.Context(), public, f.challenge(t), f.mail.LastCode(), true)
	require.NoError(t, err)
	require.NotNil(t, verified.Device)
	assert.WithinDuration(t, f.clock.now().AddDate(0, 0, days), verified.Device.ExpiresAt, time.Minute)

	require.NotNil(t, f.login(t, public, verified.Device.Value).Session)
	assert.Equal(t, domain.AuditLoginTrustedDevice, f.lastAction(t))

	assert.NotNil(t, f.login(t, public, "made up").Challenge)

	// The device replaces the code, not the password.
	_, err = f.Login(t.Context(), public, auth.Credentials{Email: email, Password: "wrong", DeviceToken: verified.Device.Value})
	require.ErrorIs(t, err, domain.ErrBadCredentials)

	devices, err := f.Devices(t.Context(), who.User.ID)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	assert.Equal(t, "Firefox on Linux", devices[0].Label)

	f.clock.advance(time.Duration(days) * 24 * time.Hour)
	assert.NotNil(t, f.login(t, public, verified.Device.Value).Challenge, "expired")
}

func TestRevokedDevice(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)

	verified, err := f.VerifyCode(t.Context(), public, f.challenge(t), f.mail.LastCode(), true)
	require.NoError(t, err)

	devices, err := f.Devices(t.Context(), who.User.ID)
	require.NoError(t, err)
	require.NoError(t, f.RevokeDevice(t.Context(), public, who.User.ID, devices[0].ID))
	require.ErrorIs(t, f.RevokeDevice(t.Context(), public, who.User.ID, devices[0].ID), domain.ErrNotFound)

	assert.NotNil(t, f.login(t, public, verified.Device.Value).Challenge)
}

func TestLoginRateLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	// Each from another address, so that only the account's own limit counts.
	from := func(i int) domain.Client { return domain.Client{IP: fmt.Sprintf("198.51.100.%d", i)} }

	for i := range 10 {
		_, err := f.Login(t.Context(), from(i), auth.Credentials{Email: email, Password: "wrong"})
		require.ErrorIs(t, err, domain.ErrBadCredentials)
	}

	var limited *domain.RateLimitError

	_, err := f.Login(t.Context(), from(10), auth.Credentials{Email: email, Password: password})
	require.ErrorAs(t, err, &limited, "the right password does not help")
	assert.Positive(t, limited.RetryAfter)
	assert.LessOrEqual(t, limited.RetryAfter, 15*time.Minute)

	assert.NotNil(t, f.login(t, tailnet, ""), "strangers cannot lock the tailnet out")

	f.clock.advance(15 * time.Minute)
	f.login(t, public, "")
}

func TestLoginRateLimitByAddress(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	try := func(ip string, i int) error {
		_, err := f.Login(t.Context(), domain.Client{IP: ip},
			auth.Credentials{Email: fmt.Sprintf("user%d@example.com", i), Password: "wrong"})

		return err
	}

	// An IPv6 network counts as one address.
	for i := range 20 {
		require.ErrorIs(t, try(fmt.Sprintf("2001:db8::%x", i+1), i), domain.ErrBadCredentials)
	}

	var limited *domain.RateLimitError
	require.ErrorAs(t, try("2001:db8::ffff", 21), &limited)
	require.ErrorIs(t, try("2001:db8:0:1::1", 22), domain.ErrBadCredentials)
}

func TestCodesRateLimitAcrossChallenges(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)

	var limited *domain.RateLimitError

	for range 3 {
		token := f.challenge(t)
		code := f.mail.LastCode()

		for range 5 {
			_, err := f.VerifyCode(t.Context(), public, token, wrongCode(code), false)
			if errors.As(err, &limited) {
				return
			}

			require.Error(t, err)
		}
	}

	t.Fatal("new challenges give as many guesses as one likes")
}

func TestResendRateLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setUp(t)
	token := f.challenge(t)

	for range 5 {
		_, err := f.ResendCode(t.Context(), public, token)
		require.NoError(t, err)
	}

	var limited *domain.RateLimitError

	_, err := f.ResendCode(t.Context(), public, token)
	require.ErrorAs(t, err, &limited)
}

func TestSessions(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)

	_, err := f.Authenticate(t.Context(), public, "")
	require.ErrorIs(t, err, domain.ErrSignedOut)
	_, err = f.Authenticate(t.Context(), public, "made up")
	require.ErrorIs(t, err, domain.ErrSignedOut)

	require.NoError(t, f.Logout(t.Context(), public, who))

	sessions, err := f.Sessions(t.Context(), who.User.ID)
	require.NoError(t, err)
	assert.Empty(t, sessions)
}

func TestSessionExpires(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.mail.Connect(nil)

	result, err := f.Setup(t.Context(), public, auth.NewAccount{Email: email, DisplayName: "Ada", Password: password})
	require.NoError(t, err)

	f.clock.advance(auth.SessionTTL - time.Minute)
	who, err := f.Authenticate(t.Context(), tailnet, result.Session.Value)
	require.NoError(t, err)
	assert.Equal(t, tailnet.IP, who.Session.IP, "where it was last used")

	f.clock.advance(time.Minute)
	_, err = f.Authenticate(t.Context(), public, result.Session.Value)
	require.ErrorIs(t, err, domain.ErrSignedOut, "being used does not extend it")
}

func TestChangePassword(t *testing.T) {
	t.Parallel()

	const next = "a new and longer password"

	f := newFixture(t)
	who, _ := f.setUp(t)

	verified, err := f.VerifyCode(t.Context(), public, f.challenge(t), f.mail.LastCode(), false)
	require.NoError(t, err)

	pending := f.challenge(t)
	pendingCode := f.mail.LastCode()

	require.ErrorIs(t, f.ChangePassword(t.Context(), public, who, "wrong", next), domain.ErrWrongPassword)

	var invalid *domain.InvalidError
	require.ErrorAs(t, f.ChangePassword(t.Context(), public, who, password, "short"), &invalid)
	require.ErrorAs(t, f.ChangePassword(t.Context(), public, who, password, password), &invalid)

	require.NoError(t, f.ChangePassword(t.Context(), public, who, password, next))
	assert.Equal(t, domain.AuditPasswordChanged, f.lastAction(t))

	_, err = f.Authenticate(t.Context(), public, verified.Session.Value)
	require.ErrorIs(t, err, domain.ErrSignedOut, "other sessions end")

	sessions, err := f.Sessions(t.Context(), who.User.ID)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, who.Session.ID, sessions[0].ID, "this one stays")

	_, err = f.VerifyCode(t.Context(), public, pending, pendingCode, false)
	require.ErrorIs(t, err, domain.ErrChallengeOver, "so do sign-ins begun with the old password")

	_, err = f.Login(t.Context(), public, auth.Credentials{Email: email, Password: password})
	require.ErrorIs(t, err, domain.ErrBadCredentials)
	_, err = f.Login(t.Context(), public, auth.Credentials{Email: email, Password: next})
	require.NoError(t, err)
}

func TestConfirmationIsLimited(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)

	for range 10 {
		_, err := f.RegenerateRecoveryCodes(t.Context(), public, who, "wrong")
		require.ErrorIs(t, err, domain.ErrWrongPassword)
	}

	var limited *domain.RateLimitError
	require.ErrorAs(t, f.ChangePassword(t.Context(), public, who, password, "a new and longer password"), &limited)
}

func TestRegenerateRecoveryCodes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, old := f.setUp(t)

	fresh, err := f.RegenerateRecoveryCodes(t.Context(), public, who, password)
	require.NoError(t, err)
	require.Len(t, fresh, 10)
	assert.Equal(t, domain.AuditRecoveryRegenerated, f.lastAction(t))

	token := f.challenge(t)
	_, err = f.VerifyCode(t.Context(), public, token, old[0], false)
	require.ErrorIs(t, err, domain.ErrWrongCode)
	_, err = f.VerifyCode(t.Context(), public, token, fresh[0], false)
	require.NoError(t, err)
}

func TestUpdateSecurity(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)
	on, days := true, 14

	user, err := f.UpdateSecurity(t.Context(), public, who.User.ID, auth.SecurityPatch{
		TailnetFastPathEnabled: &on, TrustedDeviceDays: &days,
	})
	require.NoError(t, err)
	assert.Equal(t, domain.SecuritySettings{
		Email2FAEnabled: true, TailnetFastPathEnabled: true, TrustedDeviceDays: 14,
	}, user.Security, "what is not named stays")

	for _, days := range []int{0, 91, -1} {
		var invalid *domain.InvalidError

		_, err := f.UpdateSecurity(t.Context(), public, who.User.ID, auth.SecurityPatch{TrustedDeviceDays: &days})
		require.ErrorAs(t, err, &invalid)
	}
}

func TestBreakGlass(t *testing.T) {
	t.Parallel()

	const next = "a new and longer password"

	f := newFixture(t)
	who, old := f.setUp(t)
	pending := f.challenge(t)

	codes, err := f.Reset2FA(t.Context(), "ADA@example.com", false)
	require.NoError(t, err)
	require.Len(t, codes, 10)
	assert.Equal(t, domain.Audit2FAReset, f.lastAction(t))

	_, err = f.VerifyCode(t.Context(), public, pending, old[0], false)
	require.ErrorIs(t, err, domain.ErrChallengeOver)

	codes, err = f.Reset2FA(t.Context(), email, true)
	require.NoError(t, err)
	assert.Empty(t, codes)
	assert.NotNil(t, f.login(t, public, "").Session, "no code is asked for any more")

	require.NoError(t, f.ResetPassword(t.Context(), email, next))
	assert.Equal(t, domain.AuditPasswordReset, f.lastAction(t))

	sessions, err := f.Sessions(t.Context(), who.User.ID)
	require.NoError(t, err)
	assert.Empty(t, sessions, "every session ends")

	_, err = f.Login(t.Context(), public, auth.Credentials{Email: email, Password: next})
	require.NoError(t, err)

	_, err = f.Reset2FA(t.Context(), "eve@example.com", false)
	require.ErrorContains(t, err, "eve@example.com")
	require.Error(t, f.ResetPassword(t.Context(), email, "short"))
}

func TestAuditPages(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, _ := f.setUp(t)
	days := 5

	for range 4 {
		f.allow(t, who, auth.SecurityPatch{TrustedDeviceDays: &days})
	}

	var (
		before int64
		seen   []int64
	)

	for {
		page, next, err := f.AuditPage(t.Context(), before, 2)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(page), 2)

		for _, entry := range page {
			seen = append(seen, entry.ID)
		}

		if next == 0 {
			break
		}

		before = next
	}

	assert.Equal(t, []int64{5, 4, 3, 2, 1}, seen)
}

func TestNothingSecretIsStored(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	who, codes := f.setUp(t)
	token := f.challenge(t)
	_, err := f.VerifyCode(t.Context(), public, token, f.mail.LastCode(), true)
	require.NoError(t, err)

	sessions, err := f.store.Sessions(t.Context(), who.User.ID, time.Now())
	require.NoError(t, err)

	audit, err := f.store.AuditPage(t.Context(), 0, 100)
	require.NoError(t, err)

	stored := fmt.Sprintf("%+v %+v %+v", who.User, sessions, audit)
	for _, secret := range append(codes, password, token, f.mail.LastCode()+"]") {
		assert.NotContains(t, stored, secret)
	}
}
