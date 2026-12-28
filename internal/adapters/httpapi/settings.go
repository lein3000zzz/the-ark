package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
)

const (
	settingsPath = basePath + "/settings"

	yamlType       = "application/yaml"
	exportFilename = "the-ark-settings.yaml"
)

var (
	settingsTag = []string{"Settings"}
	auditTag    = []string{"Audit log"}
)

// MailBody is the mail server's settings. The password is never shown.
type MailBody struct {
	Configured  bool   `json:"configured"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security" enum:"starttls,tls,none"`
	Username    string `json:"username"`
	HasPassword bool   `json:"has_password" doc:"Whether a password is saved"`
	FromAddress string `json:"from_address"`
	FromName    string `json:"from_name"`
}

type mailOutput struct{ Body MailBody }

// MailRequest replaces the mail server's settings.
type MailRequest struct {
	Host        string `json:"host" maxLength:"253" example:"mail.example.com"`
	Port        int    `json:"port" minimum:"1" maximum:"65535" example:"587"`
	Security    string `json:"security" enum:"starttls,tls,none"`
	Username    string `json:"username,omitempty" maxLength:"320" doc:"Empty for a server that needs no sign-in"`
	Password    string `json:"password,omitempty" doc:"Empty keeps the saved one"`
	FromAddress string `json:"from_address" maxLength:"254"`
	FromName    string `json:"from_name,omitempty" maxLength:"100"`
}

// MailTestRequest says where the test goes.
type MailTestRequest struct {
	To string `json:"to,omitempty" maxLength:"254" doc:"Empty is your own address"`
}

// MailTestReport is how the test went.
type MailTestReport struct {
	Sent  bool   `json:"sent"`
	To    string `json:"to"`
	Error string `json:"error,omitempty" doc:"What the mail server answered"`
}

type mailTestOutput struct{ Body MailTestReport }

type exportOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

// ImportRequest is a settings file.
type ImportRequest struct {
	YAML string `json:"yaml" maxLength:"524288" doc:"The text of the file"`
}

// ImportReport is what a settings file changed.
type ImportReport struct {
	Applied            []string `json:"applied" nullable:"false" doc:"The sections that were applied"`
	MailPasswordNeeded bool     `json:"mail_password_needed" doc:"Whether the mail password has to be entered again"`

	IncompleteConnectors []string `json:"incomplete_connectors,omitempty" nullable:"false" doc:"The names of the connectors whose credentials have to be entered"`
	IncompleteChannels   []string `json:"incomplete_channels,omitempty" nullable:"false" doc:"The same for the channels that alerts go to"`
}

type importOutput struct{ Body ImportReport }

type auditInput struct {
	Limit  int   `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Before int64 `query:"before" minimum:"0" doc:"Only entries older than this one, from next_before"`
}

// AuditBody is one entry of the audit log.
type AuditBody struct {
	ID            int64          `json:"id"`
	Action        string         `json:"action" example:"auth.login.2fa"`
	ActorEmail    string         `json:"actor_email" doc:"Empty when nobody was signed in"`
	ActorName     string         `json:"actor_name"`
	TargetType    string         `json:"target_type"`
	TargetID      string         `json:"target_id"`
	IPAddress     string         `json:"ip_address"`
	ViaCloudflare bool           `json:"via_cloudflare"`
	ViaTailnet    bool           `json:"via_tailnet"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     time.Time      `json:"created_at"`
}

// AuditPage is a part of the audit log, newest first.
type AuditPage struct {
	Entries    []AuditBody `json:"entries" nullable:"false"`
	NextBefore int64       `json:"next_before" doc:"The before of the next page, or 0 on the last"`
}

type auditOutput struct{ Body AuditPage }

func (h *handlers) registerSettings() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-mail-settings",
		Method:      http.MethodGet,
		Path:        settingsPath + "/mail",
		Summary:     "The mail server",
		Tags:        settingsTag,
	}), h.getMail)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-mail-settings",
		Method:      http.MethodPut,
		Path:        settingsPath + "/mail",
		Summary:     "Set up the mail server",
		Tags:        settingsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.putMail)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "test-mail-settings",
		Method:      http.MethodPost,
		Path:        settingsPath + "/mail/test",
		Summary:     "Send a test message",
		Description: "Answers 200 whether or not the message was sent, and says which.",
		Tags:        settingsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.testMail)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "export-settings",
		Method:      http.MethodGet,
		Path:        settingsPath + "/export",
		Summary:     "Download the settings",
		Description: "A YAML file without passwords, keys, sessions or hashes.",
		Tags:        settingsTag,
		Responses: map[string]*huma.Response{"200": {
			Description: "The file",
			Content:     map[string]*huma.MediaType{yamlType: {Schema: &huma.Schema{Type: huma.TypeString}}},
		}},
	}), h.exportSettings)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "import-settings",
		Method:      http.MethodPost,
		Path:        settingsPath + "/import",
		Summary:     "Apply a settings file",
		Description: "All of it or nothing. A section that the file leaves out stays as it is. Its bookmarks and widgets " +
			"replace those there are; its connectors, embeds, alert channels and alert rules are added or updated.",
		Tags: settingsTag,
		// The text grows when it is put into JSON.
		MaxBodyBytes: 2 * 1024 * 1024,
		Errors:       []int{http.StatusUnprocessableEntity},
	}), h.importSettings)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-audit",
		Method:      http.MethodGet,
		Path:        basePath + "/audit",
		Summary:     "The audit log",
		Description: "Newest first.",
		Tags:        auditTag,
	}), h.listAudit)
}

func mailBody(v mail.View) MailBody {
	body := MailBody{
		Configured:  v.Configured,
		Host:        v.Host,
		Port:        v.Port,
		Security:    string(v.Security),
		Username:    v.Username,
		HasPassword: v.HasPassword,
		FromAddress: v.FromAddress,
		FromName:    v.FromName,
	}

	// What a form starts with before anything is saved.
	if !v.Configured {
		const submissionPort = 587

		body.Port, body.Security = submissionPort, string(domain.MailSTARTTLS)
	}

	return body
}

func (h *handlers) getMail(ctx context.Context, _ *struct{}) (*mailOutput, error) {
	settings, err := h.Mail.Get(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &mailOutput{Body: mailBody(settings)}, nil
}

func (h *handlers) putMail(ctx context.Context, in *struct{ Body MailRequest }) (*mailOutput, error) {
	settings, err := h.Mail.Update(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, domain.MailSettings{
		Host:        in.Body.Host,
		Port:        in.Body.Port,
		Security:    domain.MailSecurity(in.Body.Security),
		Username:    in.Body.Username,
		FromAddress: in.Body.FromAddress,
		FromName:    in.Body.FromName,
	}, in.Body.Password)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &mailOutput{Body: mailBody(settings)}, nil
}

// testMail answers 200 for a failure too: proxies replace a 502 with a page of their own.
func (h *handlers) testMail(ctx context.Context, in *struct{ Body MailTestRequest }) (*mailTestOutput, error) {
	to, err := h.Mail.Test(ctx, visitorFrom(ctx).client, identityFrom(ctx).User, in.Body.To)

	switch {
	case err == nil:
		return &mailTestOutput{Body: MailTestReport{Sent: true, To: to}}, nil
	case errors.Is(err, domain.ErrMailNotSetUp), errors.Is(err, domain.ErrMailFailed):
		return &mailTestOutput{Body: MailTestReport{To: to, Error: sentence(err.Error())}}, nil
	default:
		return nil, h.answer(ctx, err)
	}
}

func (h *handlers) exportSettings(ctx context.Context, _ *struct{}) (*exportOutput, error) {
	file, err := h.Backup.Export(ctx, identityFrom(ctx).User)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &exportOutput{
		ContentType:        yamlType,
		ContentDisposition: `attachment; filename="` + exportFilename + `"`,
		Body:               file,
	}, nil
}

func (h *handlers) importSettings(ctx context.Context, in *struct{ Body ImportRequest }) (*importOutput, error) {
	result, err := h.Backup.Import(ctx, visitorFrom(ctx).client, identityFrom(ctx).User, []byte(in.Body.YAML))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &importOutput{Body: ImportReport{
		Applied: result.Sections, MailPasswordNeeded: result.MailPasswordNeeded,
		IncompleteConnectors: result.IncompleteConnectors, IncompleteChannels: result.IncompleteChannels,
	}}, nil
}

func (h *handlers) listAudit(ctx context.Context, in *auditInput) (*auditOutput, error) {
	entries, next, err := h.Auth.AuditPage(ctx, in.Before, in.Limit)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &auditOutput{Body: AuditPage{Entries: make([]AuditBody, len(entries)), NextBefore: next}}
	for i, entry := range entries {
		out.Body.Entries[i] = AuditBody{
			ID:            entry.ID,
			Action:        entry.Action,
			ActorEmail:    entry.ActorEmail,
			ActorName:     entry.ActorName,
			TargetType:    entry.TargetType,
			TargetID:      entry.TargetID,
			IPAddress:     entry.IP,
			ViaCloudflare: entry.ViaCloudflare,
			ViaTailnet:    entry.ViaTailnet,
			Metadata:      entry.Metadata,
			CreatedAt:     entry.CreatedAt,
		}
	}

	return out, nil
}
