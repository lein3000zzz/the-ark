// Package mail keeps the mail server's settings and tests them.
package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	settingKey = "mail.smtp"
	// passwordContext ties the encrypted password to its place.
	passwordContext = settingKey + "/password"
)

var _ ports.MailServerSource = (*Settings)(nil)

// Settings keeps how to reach the mail server, the password encrypted.
type Settings struct {
	store ports.SettingStore
	vault ports.Vault
}

// NewSettings returns the Settings in store.
func NewSettings(store ports.SettingStore, vault ports.Vault) *Settings {
	return &Settings{store: store, vault: vault}
}

// record is the settings as they are stored.
type record struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"`
	Username    string `json:"username"`
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
	// Password is sealed by the vault, or empty.
	Password string `json:"password,omitempty"`
}

func (r record) settings() domain.MailSettings {
	return domain.MailSettings{
		Host:        r.Host,
		Port:        r.Port,
		Security:    domain.MailSecurity(r.Security),
		Username:    r.Username,
		FromAddress: r.FromAddress,
		FromName:    r.FromName,
	}
}

// View is the settings as an admin sees them.
type View struct {
	domain.MailSettings

	Configured  bool
	HasPassword bool
}

// Get returns the settings. Before they are first saved, all of them are empty.
func (s *Settings) Get(ctx context.Context) (View, error) {
	saved, err := read(ctx, s.store.Setting)
	if errors.Is(err, domain.ErrNotFound) {
		return View{}, nil
	}

	if err != nil {
		return View{}, err
	}

	return view(saved), nil
}

func view(saved record) View {
	return View{MailSettings: saved.settings(), Configured: true, HasPassword: saved.Password != ""}
}

// MailServer returns the settings with the password decrypted, for sending.
func (s *Settings) MailServer(ctx context.Context) (domain.MailServer, error) {
	saved, err := read(ctx, s.store.Setting)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.MailServer{}, domain.ErrMailNotSetUp
	}

	if err != nil {
		return domain.MailServer{}, err
	}

	server := domain.MailServer{MailSettings: saved.settings()}

	if saved.Password != "" {
		server.Password, err = s.vault.Open(saved.Password, passwordContext)
		if err != nil {
			return domain.MailServer{}, domain.ErrMailPasswordUnreadable
		}
	}

	return server, nil
}

// Locked is Get within a transaction, and keeps others from changing the settings until it
// ends.
func (s *Settings) Locked(ctx context.Context, tx ports.SettingStore) (View, error) {
	saved, err := read(ctx, tx.LockSetting)
	if errors.Is(err, domain.ErrNotFound) {
		return View{}, nil
	}

	if err != nil {
		return View{}, err
	}

	return view(saved), nil
}

// PasswordChange says what becomes of the saved password.
type PasswordChange struct {
	// New replaces it, unless empty.
	New string
	// OnlySameServer drops it when the settings now name another server or user. That is for
	// settings that come from a file: a password must not follow them to a server its owner
	// did not type in.
	OnlySameServer bool
}

// Save stores new settings, within a transaction. The caller writes the audit log.
func (s *Settings) Save(
	ctx context.Context, tx ports.SettingStore, settings domain.MailSettings, password PasswordChange,
) (View, error) {
	settings, err := settings.Normalize()
	if err != nil {
		return View{}, err
	}

	if err := domain.ValidateMailPassword(password.New); err != nil {
		return View{}, err
	}

	if password.New != "" && settings.Username == "" {
		return View{}, domain.Invalid("a mail password needs a user name")
	}

	before, err := read(ctx, tx.LockSetting)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return View{}, err
	}

	next := record{
		Host:        settings.Host,
		Port:        settings.Port,
		Security:    string(settings.Security),
		Username:    settings.Username,
		FromAddress: settings.FromAddress,
		FromName:    settings.FromName,
		Password:    before.Password,
	}

	moved := next.Host != before.Host || next.Port != before.Port ||
		next.Security != before.Security || next.Username != before.Username

	switch {
	case next.Username == "":
		// Without a user there is no signing in, so there is nothing to keep it for.
		next.Password = ""
	case password.New != "":
		next.Password, err = s.vault.Seal(password.New, passwordContext)
		if err != nil {
			return View{}, fmt.Errorf("encrypt mail password: %w", err)
		}
	case password.OnlySameServer && moved:
		next.Password = ""
	}

	raw, err := json.Marshal(next) //nolint:gosec // G117: the password in it is encrypted.
	if err != nil {
		return View{}, fmt.Errorf("encode mail settings: %w", err)
	}

	if err := tx.PutSetting(ctx, settingKey, raw); err != nil {
		return View{}, fmt.Errorf("store mail settings: %w", err)
	}

	return view(next), nil
}

func read(ctx context.Context, get func(context.Context, string) (json.RawMessage, error)) (record, error) {
	raw, err := get(ctx, settingKey)
	if err != nil {
		return record{}, fmt.Errorf("read mail settings: %w", err)
	}

	var saved record
	if err := json.Unmarshal(raw, &saved); err != nil {
		// The cause could quote what is stored.
		return record{}, errors.New("read mail settings: what is stored is damaged")
	}

	return saved, nil
}

// Metadata is the settings as the audit log shows them.
func Metadata(v View) map[string]any {
	return map[string]any{
		"host":         v.Host,
		"port":         v.Port,
		"security":     string(v.Security),
		"has_password": v.HasPassword,
	}
}
