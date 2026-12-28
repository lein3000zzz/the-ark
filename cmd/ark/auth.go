package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/adapters/mailer"
	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/config"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
)

const (
	authUsage = `Usage: ark auth <command> --email <email>

For an admin who can no longer sign in. Run it where the server runs, with the same settings.

Commands:
  reset-2fa        print 10 new recovery codes, which replace the old ones
                     --disable          turn codes by mail off instead
  reset-password   set a new password and sign out everywhere; it is read from
                   the ARK_NEW_PASSWORD variable
                     --password-stdin   read it from standard input instead
`

	newPasswordVariable = "ARK_NEW_PASSWORD"
	maxPasswordInput    = 4096

	// codeKeyInfo names the key for the hashes of codes. Another name makes every recovery
	// code stop working.
	codeKeyInfo = "the-ark/auth/v1/code-hmac-sha256"
)

// newMail returns the mail settings and what sends through them.
func newMail(store ports.Store, secrets ports.Vault, log logging.Logger) (*mail.Settings, *mailer.SMTP) {
	settings := mail.NewSettings(store, secrets)

	return settings, mailer.New(settings, log)
}

// newAuth returns the service for accounts. ark hears of who signs in, and may be nil.
func newAuth(
	cfg config.Config, store ports.Store, sender ports.Mailer, ark ports.ArkEventSink, log logging.Logger,
) (*auth.Service, error) {
	key, err := vault.DeriveKey(cfg.SecretKey.Reveal(), codeKeyInfo)
	if err != nil {
		return nil, err
	}

	return auth.New(auth.Options{Store: store, Mailer: sender, Ark: ark, Log: log, CodeKey: key})
}

func runAuth(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	command := ""
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}

	switch command {
	case "reset-2fa":
		return resetTwoFactor(ctx, args, stdout, stderr)
	case "reset-password":
		return resetPassword(ctx, args, stdin, stdout, stderr)
	case "help", "-h", "--help":
		_, err := fmt.Fprint(stdout, authUsage)

		return err
	default:
		_, _ = fmt.Fprintf(stderr, "ark auth: unknown command %q\n\n%s", command, authUsage)

		return errUsage
	}
}

func resetTwoFactor(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("auth reset-2fa", flag.ContinueOnError)
	email := flags.String("email", "", "the account's address")
	disable := flags.Bool("disable", false, "turn codes by mail off instead of printing recovery codes")

	if err := parseFlags(flags, args, stderr); err != nil {
		return err
	}

	if err := requireEmail(flags, *email); err != nil {
		return err
	}

	return withAuth(ctx, func(service *auth.Service) error {
		codes, err := service.Reset2FA(ctx, *email, *disable)
		if err != nil {
			return err
		}

		if *disable {
			_, err = fmt.Fprintln(stdout, "Codes by mail are off. Sign in with the password and turn them on again in the settings.")

			return err
		}

		// Apart from the codes, so that those can go to a file.
		_, _ = fmt.Fprintln(stderr, "New recovery codes. Each works once. The old ones no longer do.")
		_, err = fmt.Fprintln(stdout, strings.Join(codes, "\n"))

		return err
	})
}

func resetPassword(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("auth reset-password", flag.ContinueOnError)
	email := flags.String("email", "", "the account's address")
	fromStdin := flags.Bool("password-stdin", false, "read the new password from standard input")

	if err := parseFlags(flags, args, stderr); err != nil {
		return err
	}

	if err := requireEmail(flags, *email); err != nil {
		return err
	}

	password := os.Getenv(newPasswordVariable)

	if *fromStdin {
		var err error
		if password, err = readPassword(stdin); err != nil {
			return err
		}
	}

	if password == "" {
		return fmt.Errorf("no new password: set %s or use --password-stdin", newPasswordVariable)
	}

	return withAuth(ctx, func(service *auth.Service) error {
		if err := service.ResetPassword(ctx, *email, password); err != nil {
			return err
		}

		_, err := fmt.Fprintln(stdout, "The password is changed and every session has ended.")

		return err
	})
}

func requireEmail(flags *flag.FlagSet, email string) error {
	if email != "" {
		return nil
	}

	_, _ = fmt.Fprintf(flags.Output(), "ark %s: --email is required\n", flags.Name())

	return errUsage
}

// readPassword takes the line break off that a shell adds, and nothing else.
func readPassword(stdin io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(stdin, maxPasswordInput+1))
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}

	if len(raw) > maxPasswordInput {
		return "", errors.New("the password is too long")
	}

	return strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r"), nil
}

// withAuth runs fn against the server's own database.
func withAuth(ctx context.Context, fn func(*auth.Service) error) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	db, err := postgres.Connect(ctx, cfg.DatabaseURL.Reveal())
	if err != nil {
		return err
	}
	defer db.Close()

	secrets, err := vault.New(cfg.SecretKey.Reveal())
	if err != nil {
		return err
	}

	log := logging.Noop()
	_, sender := newMail(db.Store(), secrets, log)

	service, err := newAuth(cfg, db.Store(), sender, nil, log)
	if err != nil {
		return err
	}

	return fn(service)
}
