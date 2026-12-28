// Package auth is accounts and sign-in: the first-run setup, passwords, codes by mail,
// recovery codes, trusted devices and sessions.
package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// SessionTTL is how long a sign-in lasts.
	SessionTTL = 30 * 24 * time.Hour
	// ChallengeTTL is how long a code can be entered.
	ChallengeTTL = 10 * time.Minute

	maxCodeAttempts = 5

	// touchInterval keeps a page's many requests from each writing to the database.
	touchInterval = time.Minute

	// mailTimeout is under the server's own limit on a response, so that a mail server that
	// does not answer still leaves time to say so.
	mailTimeout = 15 * time.Second

	// detachedTimeout is for what has to be stored even if the client has left.
	detachedTimeout = 5 * time.Second

	// Tries in each limitWindow.
	loginsPerAddress  = 20
	loginsPerAccount  = 10
	codesPerAddress   = 20
	codesPerAccount   = 10
	resendsPerAddress = 10
	resendsPerAccount = 5
	confirmsPerUser   = 10
)

// Options is what the service needs.
type Options struct {
	Store  ports.Store
	Mailer ports.Mailer
	// Ark hears of who signs in. There may be nobody.
	Ark ports.ArkEventSink
	Log logging.Logger
	// CodeKey is a secret of its own, for the hashes of codes.
	CodeKey []byte
	// HashCost is DefaultHashCost unless set.
	HashCost HashCost
	// Now is time.Now unless set.
	Now func() time.Time
}

// Service signs people in and looks after their accounts.
type Service struct {
	store     ports.Store
	mailer    ports.Mailer
	ark       ports.ArkEventSink
	log       logging.Logger
	now       func() time.Time
	passwords *passwords
	codes     codeHasher

	loginAddresses  *limiter
	loginAccounts   *limiter
	codeAddresses   *limiter
	codeAccounts    *limiter
	resendAddresses *limiter
	resendAccounts  *limiter
	confirmations   *limiter
}

// New returns a Service.
func New(opts Options) (*Service, error) {
	if len(opts.CodeKey) == 0 {
		return nil, errors.New("auth: no key for the hashes of codes")
	}

	if opts.HashCost == (HashCost{}) {
		opts.HashCost = DefaultHashCost()
	}

	if opts.Now == nil {
		opts.Now = time.Now
	}

	hasher, err := newPasswords(opts.HashCost)
	if err != nil {
		return nil, err
	}

	return &Service{
		store:           opts.Store,
		mailer:          opts.Mailer,
		ark:             opts.Ark,
		log:             opts.Log.With("component", "auth"),
		now:             opts.Now,
		passwords:       hasher,
		codes:           codeHasher{key: opts.CodeKey},
		loginAddresses:  newLimiter(loginsPerAddress, opts.Now),
		loginAccounts:   newLimiter(loginsPerAccount, opts.Now),
		codeAddresses:   newLimiter(codesPerAddress, opts.Now),
		codeAccounts:    newLimiter(codesPerAccount, opts.Now),
		resendAddresses: newLimiter(resendsPerAddress, opts.Now),
		resendAccounts:  newLimiter(resendsPerAccount, opts.Now),
		confirmations:   newLimiter(confirmsPerUser, opts.Now),
	}, nil
}

// Token is a secret for a cookie. It exists only here and in the browser.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Identity is who is asking, and through which session.
type Identity struct {
	User    domain.User
	Session domain.Session
}

// Authenticate finds the session a token belongs to, or returns domain.ErrSignedOut.
func (s *Service) Authenticate(ctx context.Context, client domain.Client, token string) (Identity, error) {
	if token == "" {
		return Identity{}, domain.ErrSignedOut
	}

	now := s.now()

	session, user, err := s.store.SessionByToken(ctx, hashToken(token), now)
	if errors.Is(err, domain.ErrNotFound) {
		return Identity{}, domain.ErrSignedOut
	}

	if err != nil {
		return Identity{}, fmt.Errorf("find session: %w", err)
	}

	if now.Sub(session.LastSeenAt) >= touchInterval {
		if err := s.store.TouchSession(ctx, session.ID, now, client.IP, client.OnTailnet()); err != nil {
			s.log.Warn(ctx, "cannot note that a session was used", logging.Err(err))
		} else {
			session.LastSeenAt, session.IP, session.ViaTailnet = now, client.IP, client.OnTailnet()
		}
	}

	return Identity{User: user, Session: session}, nil
}

// Logout ends the session.
func (s *Service) Logout(ctx context.Context, client domain.Client, who Identity) error {
	return s.store.InTx(ctx, func(tx ports.Store) error {
		if err := lockAccount(ctx, tx, who.User.ID); err != nil {
			return err
		}

		// Ended from another place in the meantime is just as good.
		if err := tx.DeleteSession(ctx, who.User.ID, who.Session.ID); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("end session: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &who.User.ID, domain.AuditLogout).
			On(domain.TargetSession, who.Session.ID.String()))
	})
}

// lockAccount comes first in every transaction that changes what belongs to an account.
// Everyone locks in the same order then, and nobody waits for one another in a circle: the
// audit log refers to the account, so each of them needs it sooner or later.
func lockAccount(ctx context.Context, tx ports.Store, user uuid.UUID) error {
	if _, err := tx.LockUser(ctx, user); err != nil {
		return fmt.Errorf("read account: %w", err)
	}

	return nil
}

// startSession signs the user in. It belongs in the transaction that proved who they are.
func (s *Service) startSession(ctx context.Context, tx ports.Store, client domain.Client, user uuid.UUID) (Token, error) {
	value, hash, err := newToken()
	if err != nil {
		return Token{}, err
	}

	now := s.now()
	token := Token{Value: value, ExpiresAt: now.Add(SessionTTL)}

	err = tx.CreateSession(ctx, domain.Session{
		ID:         uuid.New(),
		UserID:     user,
		TokenHash:  hash,
		UserAgent:  cleanAgent(client.UserAgent),
		IP:         client.IP,
		ViaTailnet: client.OnTailnet(),
		ExpiresAt:  token.ExpiresAt,
		LastSeenAt: now,
	})
	if err != nil {
		return Token{}, fmt.Errorf("store session: %w", err)
	}

	return token, nil
}

// replaceRecoveryCodes gives the user new codes. It belongs in a transaction.
func (s *Service) replaceRecoveryCodes(ctx context.Context, tx ports.Store, user uuid.UUID) ([]string, error) {
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}

	hashes := make([][]byte, len(codes))
	for i, code := range codes {
		hashes[i] = s.codes.recovery(user, code)
	}

	if err := tx.ReplaceRecoveryCodes(ctx, user, hashes); err != nil {
		return nil, fmt.Errorf("store recovery codes: %w", err)
	}

	return codes, nil
}

func (s *Service) purgeExpired(ctx context.Context) {
	if err := s.store.PurgeExpired(ctx, s.now()); err != nil {
		s.log.Warn(ctx, "cannot remove expired sessions", logging.Err(err))
	}
}

func audit(ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry) error {
	if err := tx.AddAudit(ctx, entry); err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}
