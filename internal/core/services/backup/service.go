// Package backup writes the installation's settings to a file and reads them back. The file
// has no secrets: no passwords, keys, sessions or hashes.
package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
)

const (
	formatVersion = 1

	// MaxSize is the largest file that is read.
	MaxSize = 512 * 1024

	// maxKeys is how many fields one mapping may have.
	maxKeys = 1000

	header = "# Settings of The Ark, without passwords, keys or sessions.\n"
)

// goType is where the decoder names a type of this package.
var goType = regexp.MustCompile(` in type backup\.\w+`)

// document is the file. Each field is listed here by hand, so nothing gets into a file by
// being added to a type somewhere else.
type document struct {
	Version  int              `yaml:"version"`
	Metadata *metadata        `yaml:"metadata,omitempty"`
	Mail     *mailSection     `yaml:"mail,omitempty"`
	Security *securitySection `yaml:"security,omitempty"`

	Bookmarks  []bookmarkEntry  `yaml:"bookmarks,omitempty"`
	Widgets    []widgetEntry    `yaml:"widgets,omitempty"`
	Connectors []connectorEntry `yaml:"connectors,omitempty"`
	Embeds     []embedEntry     `yaml:"embeds,omitempty"`
	Alerts     *alertSection    `yaml:"alerts,omitempty"`
}

func (d document) empty() bool {
	return d.Mail == nil && d.Security == nil && d.Bookmarks == nil && d.Widgets == nil && d.Connectors == nil &&
		d.Embeds == nil && d.Alerts == nil
}

type metadata struct {
	Name       string    `yaml:"name"`
	AppVersion string    `yaml:"app_version"`
	PublicURL  string    `yaml:"public_url"`
	ExportedAt time.Time `yaml:"exported_at"`
}

type mailSection struct {
	Host        *string `yaml:"host,omitempty"`
	Port        *int    `yaml:"port,omitempty"`
	Security    *string `yaml:"security,omitempty"`
	Username    *string `yaml:"username,omitempty"`
	FromAddress *string `yaml:"from_address,omitempty"`
	FromName    *string `yaml:"from_name,omitempty"`
}

type securitySection struct {
	Email2FAEnabled        *bool `yaml:"email_2fa_enabled,omitempty"`
	TailnetFastPathEnabled *bool `yaml:"tailnet_fast_path_enabled,omitempty"`
	TrustedDeviceDays      *int  `yaml:"trusted_device_days,omitempty"`
}

// Options is what the service needs.
type Options struct {
	Store      ports.Store
	Mail       *mail.Settings
	Bookmarks  *bookmarks.Service
	Widgets    *widgets.Service
	Connectors *telemetry.Connectors
	Embeds     *embeds.Service
	// Alerts may be nil, and then nothing about them is exported.
	Alerts       *alerts.Service
	Installation domain.Installation
}

// Service exports and imports.
type Service struct {
	store        ports.Store
	mail         *mail.Settings
	bookmarks    *bookmarks.Service
	widgets      *widgets.Service
	connectors   *telemetry.Connectors
	embeds       *embeds.Service
	alerts       *alerts.Service
	installation domain.Installation
	now          func() time.Time
}

// New returns a Service.
func New(opts Options) *Service {
	return &Service{
		store:        opts.Store,
		mail:         opts.Mail,
		bookmarks:    opts.Bookmarks,
		widgets:      opts.Widgets,
		connectors:   opts.Connectors,
		embeds:       opts.Embeds,
		alerts:       opts.Alerts,
		installation: opts.Installation,
		now:          time.Now,
	}
}

// Export returns the file with the mail settings, how this account signs in, and what the
// dashboard shows.
func (s *Service) Export(ctx context.Context, user domain.User) ([]byte, error) {
	settings, err := s.mail.Get(ctx)
	if err != nil {
		return nil, err
	}

	security := user.Security
	doc := document{
		Version: formatVersion,
		Metadata: &metadata{
			Name:       s.installation.Name,
			AppVersion: s.installation.Version,
			PublicURL:  s.installation.PublicURL,
			ExportedAt: s.now().UTC().Truncate(time.Second),
		},
		Security: &securitySection{
			Email2FAEnabled:        &security.Email2FAEnabled,
			TailnetFastPathEnabled: &security.TailnetFastPathEnabled,
			TrustedDeviceDays:      &security.TrustedDeviceDays,
		},
	}

	if settings.Configured {
		connection := string(settings.Security)
		doc.Mail = &mailSection{
			Host:        &settings.Host,
			Port:        &settings.Port,
			Security:    &connection,
			Username:    &settings.Username,
			FromAddress: &settings.FromAddress,
			FromName:    &settings.FromName,
		}
	}

	if err := s.addDashboard(ctx, &doc); err != nil {
		return nil, err
	}

	var out bytes.Buffer

	out.WriteString(header)

	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)

	if err := errors.Join(encoder.Encode(doc), encoder.Close()); err != nil {
		return nil, fmt.Errorf("write settings file: %w", err)
	}

	return out.Bytes(), nil
}

// Imported says what a file changed.
type Imported struct {
	// Sections are those the file had.
	Sections []string
	// MailPasswordNeeded means that the mail settings name a user whose password is not
	// known here, as the file cannot say it.
	MailPasswordNeeded bool
	// IncompleteConnectors are the names of those whose credentials are not known here.
	IncompleteConnectors []string
	// IncompleteChannels are the same for the channels that alerts go to.
	IncompleteChannels []string
}

// Import applies a file, all of it or nothing. A section that the file leaves out stays as it
// is. The bookmarks and the widgets of a file replace those there are; connectors, embeds, and the
// channels and rules of alerts are added or updated, and never removed.
func (s *Service) Import(
	ctx context.Context, client domain.Client, user domain.User, raw []byte,
) (Imported, error) {
	doc, err := parse(raw)
	if err != nil {
		return Imported{}, err
	}

	var result Imported

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		details := map[string]any{}

		if doc.Mail != nil {
			if err := s.importMail(ctx, tx, *doc.Mail, &result, details); err != nil {
				return err
			}
		}

		// Before the account, which every change here locks last, for the audit log.
		if err := s.importDashboard(ctx, tx, doc, &result, details); err != nil {
			return err
		}

		if doc.Security != nil {
			updated, err := auth.SaveSecurity(ctx, tx, user.ID, auth.SecurityPatch{
				Email2FAEnabled:        doc.Security.Email2FAEnabled,
				TailnetFastPathEnabled: doc.Security.TailnetFastPathEnabled,
				TrustedDeviceDays:      doc.Security.TrustedDeviceDays,
			})
			if err != nil {
				return err
			}

			result.Sections = append(result.Sections, "security")
			details["security"] = auth.SecurityMetadata(updated.Security)
		}

		if err := tx.AddAudit(ctx, domain.AuditFrom(client, &user.ID, domain.AuditImported).
			On(domain.TargetConfiguration, "").
			With(details)); err != nil {
			return fmt.Errorf("write audit log: %w", err)
		}

		return nil
	})
	if err != nil {
		return Imported{}, err
	}

	s.announce(ctx, doc)

	return result, nil
}

func (s *Service) importMail(
	ctx context.Context, tx ports.Store, section mailSection, result *Imported, details map[string]any,
) error {
	current, err := s.mail.Locked(ctx, tx)
	if err != nil {
		return err
	}

	saved, err := s.mail.Save(ctx, tx, section.over(current.MailSettings), mail.PasswordChange{OnlySameServer: true})
	if err != nil {
		return err
	}

	result.Sections = append(result.Sections, "mail")
	result.MailPasswordNeeded = saved.Username != "" && !saved.HasPassword
	details["mail"] = mail.Metadata(saved)

	return nil
}

func (s *Service) importDashboard(
	ctx context.Context, tx ports.Store, doc document, result *Imported, details map[string]any,
) error {
	var merged telemetry.Merged

	if doc.Connectors != nil {
		entries, err := toConnectors(doc.Connectors)
		if err != nil {
			return err
		}

		if merged, err = s.connectors.Merge(ctx, tx, entries); err != nil {
			return err
		}

		result.IncompleteConnectors = merged.Incomplete
		result.Sections = append(result.Sections, "connectors")
		details["connectors"] = len(entries)
	}

	// After the connectors, whose rows a poll locks before it looks for alerts. To remove a bookmark takes
	// the lock of the alerts, so the other way around the two could wait for one another.
	if doc.Bookmarks != nil {
		entries, err := toBookmarks(doc.Bookmarks)
		if err != nil {
			return err
		}

		if err := s.bookmarks.Replace(ctx, tx, entries); err != nil {
			return err
		}

		result.Sections = append(result.Sections, "bookmarks")
		details["bookmarks"] = len(entries)
	}

	// After the connectors, as one may be about one of those.
	if doc.Widgets != nil {
		entries, err := toWidgets(doc.Widgets, merged.IDs)
		if err != nil {
			return err
		}

		if err := s.widgets.Replace(ctx, tx, entries); err != nil {
			return err
		}

		result.Sections = append(result.Sections, "widgets")
		details["widgets"] = len(entries)
	}

	// Last, as they are about the others.
	if doc.Embeds != nil {
		entries, err := toEmbeds(doc.Embeds, merged.IDs)
		if err != nil {
			return err
		}

		if err := s.embeds.Merge(ctx, tx, entries); err != nil {
			return err
		}

		result.Sections = append(result.Sections, "embeds")
		details["embeds"] = len(entries)
	}

	if doc.Alerts != nil {
		return s.importAlerts(ctx, tx, *doc.Alerts, merged.IDs, result, details)
	}

	return nil
}

// announce tells the open pages and the scheduler, once everything is stored.
func (s *Service) announce(ctx context.Context, doc document) {
	if doc.Bookmarks != nil {
		s.bookmarks.Imported()
	}

	if doc.Widgets != nil {
		s.widgets.Imported()
	}

	if doc.Connectors != nil {
		s.connectors.Imported()
	}

	if doc.Embeds != nil {
		s.embeds.Imported()
	}

	if doc.Alerts != nil {
		s.alerts.Imported(ctx)
	}
}

// over returns the settings with what the file says in place of what there was.
func (m mailSection) over(settings domain.MailSettings) domain.MailSettings {
	replace(&settings.Host, m.Host)
	replace(&settings.Port, m.Port)
	replace(&settings.Username, m.Username)
	replace(&settings.FromAddress, m.FromAddress)
	replace(&settings.FromName, m.FromName)

	if m.Security != nil {
		settings.Security = domain.MailSecurity(*m.Security)
	}

	return settings
}

func replace[T any](target, value *T) {
	if value != nil {
		*target = *value
	}
}

// parse is strict: a field it does not know is an error, and so is a password.
func parse(raw []byte) (document, error) {
	if len(raw) > MaxSize {
		return document{}, domain.Invalid("the file is larger than %d KiB", MaxSize/1024)
	}

	if err := checkShape(raw); err != nil {
		return document{}, err
	}

	var doc document

	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)

	err := decoder.Decode(&doc)
	if errors.Is(err, io.EOF) {
		return document{}, domain.Invalid("the file is empty")
	}

	if err != nil {
		return document{}, domain.Invalid("the file is not valid: %s", describe(err))
	}

	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return document{}, domain.Invalid("the file must hold one document")
	}

	if doc.Version != formatVersion {
		return document{}, domain.Invalid("the file must say version: %d", formatVersion)
	}

	if doc.empty() {
		return document{}, domain.Invalid("the file has no settings in it")
	}

	return doc, nil
}

// checkShape refuses what would make a small file large in memory: aliases, which stand for a
// copy of something else, and mappings with the same key again and again.
func checkShape(raw []byte) error {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return domain.Invalid("the file is not valid: %s", describe(err))
	}

	return checkNode(&root)
}

func checkNode(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode {
		return domain.Invalid("the file is not valid: line %d: aliases are not supported", node.Line)
	}

	if node.Kind == yaml.MappingNode {
		if len(node.Content)/2 > maxKeys {
			return domain.Invalid("the file is not valid: line %d: more than %d fields", node.Line, maxKeys)
		}

		seen := make(map[string]struct{}, len(node.Content)/2)

		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if _, twice := seen[key.Value]; twice && key.Kind == yaml.ScalarNode {
				return domain.Invalid("the file is not valid: line %d: the same field twice", key.Line)
			}

			seen[key.Value] = struct{}{}
		}
	}

	for _, child := range node.Content {
		if err := checkNode(child); err != nil {
			return err
		}
	}

	return nil
}

// describe puts what the decoder says on one line, without the names of Go types.
func describe(err error) string {
	var typeErr *yaml.TypeError

	text := err.Error()
	if errors.As(err, &typeErr) {
		text = strings.Join(typeErr.Errors, "; ")
	}

	text = strings.TrimPrefix(text, "yaml: ")

	return domain.CleanReason(goType.ReplaceAllString(text, ""))
}
