package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// MailProblem is why no code was sent. It says nothing about the mail server, as whoever
// sees it has only half signed in.
type MailProblem string

// Why no code was sent.
const (
	MailProblemNone          MailProblem = ""
	MailProblemNotConfigured MailProblem = "not_configured"
	MailProblemSendFailed    MailProblem = "send_failed"
)

// Credentials is the first step of signing in.
type Credentials struct {
	Email    string
	Password string
	// DeviceToken is the trusted device's, if the browser has one.
	DeviceToken string
}

// LoginResult is either a session or a challenge that asks for a code.
type LoginResult struct {
	Session   *Token
	Challenge *PendingChallenge
}

// PendingChallenge is a sign-in that waits for a code. Without mail, a recovery code
// completes it.
type PendingChallenge struct {
	Token       Token
	EmailHint   string
	MailSent    bool
	MailProblem MailProblem
}

// Login checks email and password. Then, in this order: a tailnet device with the fast path
// on, a trusted device, and an account without 2FA are signed in; anyone else gets a
// challenge.
func (s *Service) Login(ctx context.Context, client domain.Client, credentials Credentials) (LoginResult, error) {
	user, err := s.checkPassword(ctx, client, credentials.Email, credentials.Password)
	if err != nil {
		return LoginResult{}, err
	}

	var (
		result    LoginResult
		challenge domain.Challenge
		code      string
	)

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		current, err := tx.LockUser(ctx, user.ID)
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}

		// Changed while the old one was being checked.
		if current.PasswordHash != user.PasswordHash {
			return domain.ErrBadCredentials
		}

		action, err := s.withoutCode(ctx, tx, client, current, credentials.DeviceToken)
		if err != nil {
			return err
		}

		if action == "" {
			result.Challenge, challenge, code, err = s.startChallenge(ctx, tx, current)

			return err
		}

		session, err := s.startSession(ctx, tx, client, current.ID)
		if err != nil {
			return err
		}

		result.Session = &session

		return audit(ctx, tx, domain.AuditFrom(client, &current.ID, action))
	})
	if err != nil {
		return LoginResult{}, err
	}

	if result.Challenge != nil {
		result.Challenge.MailProblem = s.mailCode(ctx, user.Email, challenge, code)
		result.Challenge.MailSent = result.Challenge.MailProblem == MailProblemNone
	} else {
		s.signedIn(client, user)
		s.tell(ctx, domain.ArkNewSignIn, "New sign-in to The Ark", client)
	}

	s.purgeExpired(ctx)

	return result, nil
}

// checkPassword takes the same time whether or not the account exists.
func (s *Service) checkPassword(ctx context.Context, client domain.Client, email, password string) (domain.User, error) {
	normalized, invalid := domain.NormalizeEmail(email)

	if err := s.loginAddresses.take(addressKey(client)); err != nil {
		return domain.User{}, err
	}

	// What is not an address cannot have an account, and could be of any length.
	if invalid != nil || len(password) > 4*domain.MaxPasswordLength {
		if err := s.passwords.verifyNobody(ctx, ""); err != nil {
			return domain.User{}, err
		}

		return domain.User{}, s.failed(ctx, client, nil, "password")
	}

	if err := s.loginAccounts.take(accountKey(client, normalized)); err != nil {
		return domain.User{}, err
	}

	user, err := s.store.UserByEmail(ctx, normalized)
	if errors.Is(err, domain.ErrNotFound) {
		if err := s.passwords.verifyNobody(ctx, password); err != nil {
			return domain.User{}, err
		}

		return domain.User{}, s.failed(ctx, client, nil, "password")
	}

	if err != nil {
		return domain.User{}, fmt.Errorf("find account: %w", err)
	}

	ok, err := s.passwords.verify(ctx, password, user.PasswordHash)
	if err != nil {
		return domain.User{}, fmt.Errorf("check password: %w", err)
	}

	if !ok {
		return domain.User{}, s.failed(ctx, client, &user.ID, "password")
	}

	return user, nil
}

// failed records a sign-in that did not work and returns what to answer. The address that
// was tried is left out when it has no account: people mistype passwords into that field.
func (s *Service) failed(ctx context.Context, client domain.Client, user *uuid.UUID, reason string) error {
	entry := domain.AuditFrom(client, user, domain.AuditLoginFailed).
		With(map[string]any{"reason": reason, "known_account": user != nil})

	s.record(ctx, entry)

	if reason == "code" {
		return domain.ErrWrongCode
	}

	return domain.ErrBadCredentials
}

// record writes an entry whether or not the client is still there: leaving early must not
// keep an attempt out of the audit log.
func (s *Service) record(ctx context.Context, entry domain.AuditEntry) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedTimeout)
	defer cancel()

	if err := s.store.AddAudit(ctx, entry); err != nil {
		s.log.Warn(ctx, "cannot write to the audit log", "action", entry.Action, logging.Err(err))
	}
}

// withoutCode returns the audit action that signs the user in without a code, or nothing if
// a code is needed.
func (s *Service) withoutCode(
	ctx context.Context, tx ports.Store, client domain.Client, user domain.User, deviceToken string,
) (string, error) {
	if client.OnTailnet() && user.Security.TailnetFastPathEnabled {
		return domain.AuditLoginTailnet, nil
	}

	if deviceToken != "" {
		_, err := tx.UseDevice(ctx, user.ID, hashToken(deviceToken), client.IP, s.now())
		if err == nil {
			return domain.AuditLoginTrustedDevice, nil
		}

		if !errors.Is(err, domain.ErrNotFound) {
			return "", fmt.Errorf("find trusted device: %w", err)
		}
	}

	if !user.Security.Email2FAEnabled {
		return domain.AuditLogin, nil
	}

	return "", nil
}

func (s *Service) startChallenge(
	ctx context.Context, tx ports.Store, user domain.User,
) (*PendingChallenge, domain.Challenge, string, error) {
	token, tokenHash, err := newToken()
	if err != nil {
		return nil, domain.Challenge{}, "", err
	}

	code, err := newOTP()
	if err != nil {
		return nil, domain.Challenge{}, "", err
	}

	now := s.now()
	id := uuid.New()
	challenge := domain.Challenge{
		ID:          id,
		UserID:      user.ID,
		TokenHash:   tokenHash,
		CodeHash:    s.codes.otp(id, code),
		MaxAttempts: maxCodeAttempts,
		ExpiresAt:   now.Add(ChallengeTTL),
		CreatedAt:   now,
	}

	if err := tx.CreateChallenge(ctx, challenge); err != nil {
		return nil, domain.Challenge{}, "", fmt.Errorf("store challenge: %w", err)
	}

	return &PendingChallenge{
		Token:     Token{Value: token, ExpiresAt: challenge.ExpiresAt},
		EmailHint: hintEmail(user.Email),
	}, challenge, code, nil
}

// mailCode sends the code of a challenge. A failure is not an error of the sign-in, which a
// recovery code can still complete. The code itself stops working then: nobody has received
// it, so whoever enters it has guessed.
func (s *Service) mailCode(ctx context.Context, to string, challenge domain.Challenge, code string) MailProblem {
	sendCtx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()

	message, err := messages.LoginCode(to, code, ChallengeTTL)
	if err == nil {
		err = s.mailer.Send(sendCtx, message)
	}

	if err != nil {
		s.voidCode(ctx, challenge)
	}

	switch {
	case err == nil:
		return MailProblemNone
	case errors.Is(err, domain.ErrMailNotSetUp):
		return MailProblemNotConfigured
	default:
		s.log.Warn(ctx, "cannot send a sign-in code", logging.Err(err))

		return MailProblemSendFailed
	}
}

// voidCode leaves a challenge that only a recovery code can complete.
func (s *Service) voidCode(ctx context.Context, challenge domain.Challenge) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedTimeout)
	defer cancel()

	_, nothing, err := newToken()
	if err == nil {
		err = s.store.ReplaceCode(ctx, challenge.ID, nothing, challenge.ExpiresAt, s.now())
	}

	if err != nil {
		s.log.Warn(ctx, "cannot void a code that was not sent", logging.Err(err))
	}
}

// signedIn gives back the tries that a completed sign-in used.
func (s *Service) signedIn(client domain.Client, user domain.User) {
	s.loginAddresses.forget(addressKey(client))
	s.loginAccounts.forget(accountKey(client, user.Email))
	s.codeAddresses.forget(addressKey(client))
	s.codeAccounts.forget(accountKey(client, user.Email))
}

// VerifyResult is a completed sign-in. Device is set if the browser is to be trusted.
type VerifyResult struct {
	Session Token
	Device  *Token
}

// VerifyCode completes a sign-in with the code from the mail or with a recovery code. It
// returns domain.ErrWrongCode while there are attempts left, domain.ErrChallengeOver after.
func (s *Service) VerifyCode(
	ctx context.Context, client domain.Client, challengeToken, code string, remember bool,
) (VerifyResult, error) {
	if err := s.codeAddresses.take(addressKey(client)); err != nil {
		return VerifyResult{}, err
	}

	pending, user, err := s.pendingChallenge(ctx, challengeToken)
	if err != nil {
		return VerifyResult{}, err
	}

	// A challenge has its own few attempts. This bounds how many challenges can be tried by
	// someone who knows the password.
	if err := s.codeAccounts.take(accountKey(client, user.Email)); err != nil {
		return VerifyResult{}, err
	}

	challenge, err := s.store.CountAttempt(ctx, pending.TokenHash, s.now())
	if errors.Is(err, domain.ErrNotFound) {
		return VerifyResult{}, domain.ErrChallengeOver
	}

	if err != nil {
		return VerifyResult{}, fmt.Errorf("count attempt: %w", err)
	}

	result, err := s.completeChallenge(ctx, client, challenge, normalizeCode(code), remember)
	if errors.Is(err, domain.ErrWrongCode) {
		return VerifyResult{}, s.wrongCode(ctx, client, challenge)
	}

	if err != nil {
		return VerifyResult{}, err
	}

	s.signedIn(client, user)
	s.tell(ctx, domain.ArkNewSignIn, "New sign-in to The Ark", client)

	if result.Device != nil {
		s.tell(ctx, domain.ArkNewDevice, "A device can now sign in to The Ark without a code", client)
	}

	s.purgeExpired(ctx)

	return result, nil
}

// tell passes on what happened, after it was stored. It does not say whose account it was: whoever gets
// this knows.
func (s *Service) tell(ctx context.Context, kind, summary string, client domain.Client) {
	if s.ark == nil {
		return
	}

	way := "from the local network"

	switch {
	case client.ViaCloudflare, client.ViaTunnelProxy:
		way = "from the internet"
	case client.OnTailnet():
		way = "from the tailnet"
	}

	s.ark.Raise(ctx, domain.ArkEvent{
		Kind: kind, Summary: summary, Detail: fmt.Sprintf("%s, %s (%s)", DescribeAgent(client.UserAgent), way, client.IP), At: s.now(),
	})
}

func (s *Service) wrongCode(ctx context.Context, client domain.Client, challenge domain.Challenge) error {
	err := s.failed(ctx, client, &challenge.UserID, "code")
	if challenge.Attempts < challenge.MaxAttempts {
		return err
	}

	s.record(ctx, domain.AuditFrom(client, &challenge.UserID, domain.AuditLoginLocked))

	return domain.ErrChallengeOver
}

// completeChallenge spends the code and signs in, or does neither.
func (s *Service) completeChallenge(
	ctx context.Context, client domain.Client, challenge domain.Challenge, code string, remember bool,
) (VerifyResult, error) {
	var result VerifyResult

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		user, err := tx.LockUser(ctx, challenge.UserID)
		if err != nil {
			return fmt.Errorf("read account: %w", err)
		}

		action, err := s.spendCode(ctx, tx, challenge, code)
		if err != nil {
			return err
		}

		err = tx.UseChallenge(ctx, challenge.ID, challenge.CodeHash, s.now())
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrChallengeOver
		}

		if err != nil {
			return fmt.Errorf("end challenge: %w", err)
		}

		result.Session, err = s.startSession(ctx, tx, client, user.ID)
		if err != nil {
			return err
		}

		if remember {
			result.Device, err = s.trustDevice(ctx, tx, client, user)
			if err != nil {
				return err
			}
		}

		return audit(ctx, tx, domain.AuditFrom(client, &user.ID, action).
			With(map[string]any{"device_trusted": remember}))
	})
	if err != nil {
		return VerifyResult{}, err
	}

	return result, nil
}

// spendCode checks the code and returns the audit action it stands for.
func (s *Service) spendCode(ctx context.Context, tx ports.Store, challenge domain.Challenge, code string) (string, error) {
	switch {
	case isOTP(code):
		if subtle.ConstantTimeCompare(s.codes.otp(challenge.ID, code), challenge.CodeHash) != 1 {
			return "", domain.ErrWrongCode
		}

		return domain.AuditLogin2FA, nil
	case isRecoveryCode(code):
		err := tx.UseRecoveryCode(ctx, challenge.UserID, s.codes.recovery(challenge.UserID, code), s.now())
		if errors.Is(err, domain.ErrNotFound) {
			return "", domain.ErrWrongCode
		}

		if err != nil {
			return "", fmt.Errorf("use recovery code: %w", err)
		}

		return domain.AuditLoginRecoveryCode, nil
	default:
		return "", domain.ErrWrongCode
	}
}

func (s *Service) trustDevice(ctx context.Context, tx ports.Store, client domain.Client, user domain.User) (*Token, error) {
	value, hash, err := newToken()
	if err != nil {
		return nil, err
	}

	now := s.now()
	token := &Token{Value: value, ExpiresAt: now.AddDate(0, 0, user.Security.TrustedDeviceDays)}

	err = tx.CreateDevice(ctx, domain.TrustedDevice{
		ID:         uuid.New(),
		UserID:     user.ID,
		TokenHash:  hash,
		Label:      DescribeAgent(client.UserAgent),
		IP:         client.IP,
		ExpiresAt:  token.ExpiresAt,
		LastUsedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("store trusted device: %w", err)
	}

	return token, nil
}

// ResendCode replaces the code of a challenge and mails the new one. The attempts already
// made still count.
func (s *Service) ResendCode(ctx context.Context, client domain.Client, challengeToken string) (PendingChallenge, error) {
	if err := s.resendAddresses.take(addressKey(client)); err != nil {
		return PendingChallenge{}, err
	}

	challenge, user, err := s.pendingChallenge(ctx, challengeToken)
	if err != nil {
		return PendingChallenge{}, err
	}

	if err := s.resendAccounts.take(accountKey(client, user.Email)); err != nil {
		return PendingChallenge{}, err
	}

	pending := PendingChallenge{
		Token:     Token{Value: challengeToken, ExpiresAt: challenge.ExpiresAt},
		EmailHint: hintEmail(user.Email),
	}

	// The code that was sent before stays good if there is no way to send another.
	ready, err := s.mailer.SetUp(ctx)
	if err != nil {
		return PendingChallenge{}, fmt.Errorf("read mail settings: %w", err)
	}

	if !ready {
		pending.MailProblem = MailProblemNotConfigured

		return pending, nil
	}

	code, err := newOTP()
	if err != nil {
		return PendingChallenge{}, err
	}

	now := s.now()
	challenge.ExpiresAt = now.Add(ChallengeTTL)
	pending.Token.ExpiresAt = challenge.ExpiresAt

	err = s.store.ReplaceCode(ctx, challenge.ID, s.codes.otp(challenge.ID, code), challenge.ExpiresAt, now)
	if errors.Is(err, domain.ErrNotFound) {
		return PendingChallenge{}, domain.ErrChallengeOver
	}

	if err != nil {
		return PendingChallenge{}, fmt.Errorf("store code: %w", err)
	}

	pending.MailProblem = s.mailCode(ctx, user.Email, challenge, code)
	pending.MailSent = pending.MailProblem == MailProblemNone

	return pending, nil
}

func (s *Service) pendingChallenge(ctx context.Context, token string) (domain.Challenge, domain.User, error) {
	if token == "" {
		return domain.Challenge{}, domain.User{}, domain.ErrChallengeOver
	}

	challenge, err := s.store.Challenge(ctx, hashToken(token), s.now())
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Challenge{}, domain.User{}, domain.ErrChallengeOver
	}

	if err != nil {
		return domain.Challenge{}, domain.User{}, fmt.Errorf("find challenge: %w", err)
	}

	user, err := s.store.User(ctx, challenge.UserID)
	if err != nil {
		return domain.Challenge{}, domain.User{}, fmt.Errorf("read account: %w", err)
	}

	return challenge, user, nil
}

// hintEmail shows enough of an address to recognize one's own.
func hintEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return ""
	}

	first := []rune(email)[0]

	return string(first) + "•••" + email[at:]
}
