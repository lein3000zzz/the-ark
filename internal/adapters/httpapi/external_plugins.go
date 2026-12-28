package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/plugins"
)

const (
	externalPluginsPath = pluginsPath + "/external"

	bundleType = "application/gzip"
	// uploadTimeout is for a bundle that comes over a slow line. Everything else has to be quicker.
	uploadTimeout = 5 * time.Minute
)

// ExternalPluginBody is a plugin that did not come with The Ark.
type ExternalPluginBody struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Version     string                `json:"version"`
	Description string                `json:"description"`
	Category    domain.PluginCategory `json:"category" enum:"connector,alert_channel,widget"`
	SHA256      string                `json:"sha256" doc:"The digest that its program must have, in hex"`
	Signed      bool                  `json:"signed" doc:"Whether it comes with a signature. Whether that counts is looked at when it starts"`

	RequestedPermissions []domain.PluginPermission `json:"requested_permissions" nullable:"false" enum:"network:outbound,network:private,secrets:read,actions:execute,embeds:public"`
	ApprovedPermissions  []domain.PluginPermission `json:"approved_permissions" nullable:"false" enum:"network:outbound,network:private,secrets:read,actions:execute,embeds:public"`

	Enabled          bool                  `json:"enabled" doc:"Whether it is to run"`
	Status           domain.ExternalStatus `json:"status" enum:"pending_approval,stopped,running,crashed,checksum_mismatch,signature_invalid"`
	LastError        string                `json:"last_error" doc:"Why it does not run, or empty"`
	AllowUnsandboxed bool                  `json:"allow_unsandboxed" doc:"Whether it may run where the system cannot lock it in"`
	Sandboxed        bool                  `json:"sandboxed" doc:"Whether the system locks it in. False unless it runs"`
	LastStartedAt    *time.Time            `json:"last_started_at"`
	InstalledAt      time.Time             `json:"installed_at"`
	UpdatedAt        time.Time             `json:"updated_at"`
}

// PluginHostBody is what can be done with external plugins here.
type PluginHostBody struct {
	PluginsDirConfigured bool  `json:"plugins_dir_configured" doc:"Whether there is a directory for them. Without one there are none"`
	SandboxAvailable     bool  `json:"sandbox_available" doc:"Whether the system can lock them in"`
	SignatureRequired    bool  `json:"signature_required" doc:"Whether only those run that someone who is trusted has signed"`
	MaxBundleBytes       int64 `json:"max_bundle_bytes" doc:"How large a bundle can be"`
}

// ExternalPluginList is the external plugins, the oldest first.
type ExternalPluginList struct {
	Host    PluginHostBody       `json:"host"`
	Plugins []ExternalPluginBody `json:"plugins" nullable:"false"`
}

type externalPluginsOutput struct{ Body ExternalPluginList }

type externalPluginOutput struct{ Body ExternalPluginBody }

// PluginProblemBody is something in the directory for plugins that is none.
type PluginProblemBody struct {
	ID     string `json:"id" doc:"The name of its directory"`
	Reason string `json:"reason"`
}

// PluginScanReport is what a look at the directory for plugins has brought.
type PluginScanReport struct {
	Added    []string            `json:"added" nullable:"false" doc:"The ids of those that are new"`
	Updated  []string            `json:"updated" nullable:"false" doc:"The ids of those that are not as they were"`
	Problems []PluginProblemBody `json:"problems" nullable:"false"`
}

type pluginScanOutput struct{ Body PluginScanReport }

// PluginApprovalRequest is what a plugin may do.
type PluginApprovalRequest struct {
	Permissions      []domain.PluginPermission `json:"permissions" maxItems:"20" nullable:"false" enum:"network:outbound,network:private,secrets:read,actions:execute,embeds:public" doc:"Everything it may do. It can be turned on once that is all that it asks for"`
	AllowUnsandboxed bool                      `json:"allow_unsandboxed,omitempty" doc:"Whether it may run where the system cannot lock it in"`
}

type externalPluginInput struct {
	ID string `path:"id" maxLength:"32"`
}

// installInput takes the bundle as it comes, rather than all of it into the memory.
type installInput struct{ bundle io.Reader }

// Resolve is called once it is known who asks.
func (in *installInput) Resolve(ctx huma.Context) []error {
	in.bundle = ctx.BodyReader()

	_, w := humago.Unwrap(ctx)
	controller, end := http.NewResponseController(w), time.Now().Add(uploadTimeout)

	for _, extend := range []func(time.Time) error{controller.SetReadDeadline, controller.SetWriteDeadline} {
		if err := extend(end); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return []error{err}
		}
	}

	return nil
}

var _ huma.Resolver = (*installInput)(nil)

func (h *handlers) registerExternalPlugins() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-external-plugins",
		Method:      http.MethodGet,
		Path:        externalPluginsPath,
		Summary:     "The plugins that did not come with The Ark",
		Description: "Also those that do not run. Those that do are among the plugins of list-plugins as well.",
		Tags:        pluginsTag,
	}), h.listExternalPlugins)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "scan-external-plugins",
		Method:      http.MethodPost,
		Path:        externalPluginsPath + "/scan",
		Summary:     "Look for plugins in the directory for them",
		Description: "What is new waits to be approved, and so does what asks for more than before.",
		Tags:        pluginsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.scanExternalPlugins)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "install-external-plugin",
		Method:      http.MethodPost,
		Path:        externalPluginsPath + "/install",
		Summary:     "Install a plugin from a bundle",
		Description: "The body is a .tar.gz with an ark-plugin.json and the program that it names. A new plugin waits to be approved. " +
			"One that is there already is replaced, and has to be approved again if it asks for more than before.",
		Tags: pluginsTag,
		RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{
			bundleType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
		}},
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.installExternalPlugin)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "approve-external-plugin",
		Method:      http.MethodPost,
		Path:        externalPluginsPath + "/{id}/approve",
		Summary:     "Say what a plugin may do",
		Description: "It replaces what was approved before. If the plugin runs, it is started again.",
		Tags:        pluginsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.approveExternalPlugin)

	for _, one := range []struct {
		name, summary string
		do            func(context.Context, *externalPluginInput) (*externalPluginOutput, error)
	}{
		{"enable", "Start a plugin, now and with the server", h.enableExternalPlugin},
		{"disable", "End a plugin, and keep it from starting", h.disableExternalPlugin},
		{"restart", "End a plugin and start it again", h.restartExternalPlugin},
	} {
		huma.Register(h.api, h.protected(huma.Operation{
			OperationID: one.name + "-external-plugin",
			Method:      http.MethodPost,
			Path:        externalPluginsPath + "/{id}/" + one.name,
			Summary:     one.summary,
			Description: "Answers 424 when the plugin does not start, with the reason.",
			Tags:        pluginsTag,
			Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusFailedDependency},
		}), one.do)
	}

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "uninstall-external-plugin",
		Method:        http.MethodDelete,
		Path:          externalPluginsPath + "/{id}",
		Summary:       "End a plugin and delete it",
		Description:   "Its connectors, widgets and embeds stay, and work again if it is installed once more.",
		Tags:          pluginsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.uninstallExternalPlugin)
}

func externalPluginBody(view plugins.View) ExternalPluginBody {
	return ExternalPluginBody{
		ID: view.ID, Name: view.Name, Version: view.Version, Description: view.Description, Category: view.Category, SHA256: view.SHA256,
		Signed: view.Signature != "", RequestedPermissions: view.Requested, ApprovedPermissions: view.Approved, Enabled: view.Enabled,
		Status: view.Status, LastError: view.LastError, AllowUnsandboxed: view.AllowUnsandboxed, Sandboxed: view.Sandboxed,
		LastStartedAt: view.LastStartedAt, InstalledAt: view.InstalledAt, UpdatedAt: view.UpdatedAt,
	}
}

func (h *handlers) externalPlugin(ctx context.Context, view plugins.View, err error) (*externalPluginOutput, error) {
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &externalPluginOutput{Body: externalPluginBody(view)}, nil
}

func (h *handlers) listExternalPlugins(ctx context.Context, _ *struct{}) (*externalPluginsOutput, error) {
	overview, err := h.Plugins.Overview(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	list := ExternalPluginList{
		Host: PluginHostBody{
			PluginsDirConfigured: overview.Host.Configured, SandboxAvailable: overview.Host.Sandbox,
			SignatureRequired: overview.Host.SignatureRequired, MaxBundleBytes: overview.Host.MaxBundleSize,
		},
		Plugins: make([]ExternalPluginBody, len(overview.Plugins)),
	}

	for i, plugin := range overview.Plugins {
		list.Plugins[i] = externalPluginBody(plugin)
	}

	return &externalPluginsOutput{Body: list}, nil
}

func (h *handlers) scanExternalPlugins(ctx context.Context, _ *struct{}) (*pluginScanOutput, error) {
	found, err := h.Plugins.Scan(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	report := PluginScanReport{Added: found.Added, Updated: found.Updated, Problems: make([]PluginProblemBody, len(found.Problems))}
	for i, problem := range found.Problems {
		report.Problems[i] = PluginProblemBody{ID: problem.ID, Reason: sentence(problem.Reason)}
	}

	return &pluginScanOutput{Body: report}, nil
}

func (h *handlers) installExternalPlugin(ctx context.Context, in *installInput) (*externalPluginOutput, error) {
	view, err := h.Plugins.Install(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.bundle)

	return h.externalPlugin(ctx, view, err)
}

func (h *handlers) approveExternalPlugin(ctx context.Context, in *struct {
	ID   string `path:"id" maxLength:"32"`
	Body PluginApprovalRequest
},
) (*externalPluginOutput, error) {
	view, err := h.Plugins.Approve(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID, plugins.Approval{
		Permissions: in.Body.Permissions, Unsandboxed: in.Body.AllowUnsandboxed,
	})

	return h.externalPlugin(ctx, view, err)
}

func (h *handlers) enableExternalPlugin(ctx context.Context, in *externalPluginInput) (*externalPluginOutput, error) {
	view, err := h.Plugins.Enable(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)

	return h.externalPlugin(ctx, view, err)
}

func (h *handlers) disableExternalPlugin(ctx context.Context, in *externalPluginInput) (*externalPluginOutput, error) {
	view, err := h.Plugins.Disable(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)

	return h.externalPlugin(ctx, view, err)
}

func (h *handlers) restartExternalPlugin(ctx context.Context, in *externalPluginInput) (*externalPluginOutput, error) {
	view, err := h.Plugins.Restart(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)

	return h.externalPlugin(ctx, view, err)
}

func (h *handlers) uninstallExternalPlugin(ctx context.Context, in *externalPluginInput) (*struct{}, error) {
	if err := h.Plugins.Uninstall(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}
