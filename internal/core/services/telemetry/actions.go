package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// maxParamsSize is how much can be sent along with an action or a query.
	maxParamsSize = 16 * 1024
	// maxAnswerSize is how much can come back. It is not stored.
	maxAnswerSize = 8 * 1024 * 1024
)

// Command is an action or a query for a connector.
type Command struct {
	// Plugin is the ID of the one that the command is for, if the caller cares. A connector of another
	// one is refused.
	Plugin string
	Name   string
	// Params are what else it needs, as an object.
	Params json.RawMessage
	// Confirmed says that whoever wants this was asked whether they mean it.
	Confirmed bool
}

func (c Command) clean() (Command, error) {
	if len(c.Params) == 0 || string(c.Params) == "null" {
		c.Params = json.RawMessage("{}")
	}

	params, err := domain.CleanObject(c.Params)
	if err != nil || len(params) > maxParamsSize {
		return Command{}, domain.Invalid("the parameters must be an object of at most %d KiB", maxParamsSize/1024)
	}

	c.Params = params

	return c, nil
}

// find returns the connector that a command is for, and the ID of the plugin that is to carry it out.
// With an error that ID may be there all the same: then it is known what was tried.
func (s *Connectors) find(
	ctx context.Context, id uuid.UUID, command Command,
) (connector domain.Connector, snapshot *domain.Snapshot, plugin string, err error) {
	connector, snapshot, err = s.Get(ctx, id)
	if err != nil {
		return domain.Connector{}, nil, command.Plugin, err
	}

	if command.Plugin != "" && command.Plugin != string(connector.Kind) {
		return connector, nil, command.Plugin, domain.Invalid("this connector is not one of the kind %s", command.Plugin)
	}

	// What was read before a change may be about another system, whose parts have the same numbers and
	// other names.
	if snapshot != nil && snapshot.RecordedAt.Before(connector.UpdatedAt) {
		snapshot = nil
	}

	return connector, snapshot, string(connector.Kind), nil
}

// attempt is what is known of an action so far.
type attempt struct {
	command   Command
	plugin    string
	manifest  domain.PluginManifest
	spec      domain.ActionSpec
	executor  ports.ActionExecutor
	about     domain.PluginActionDescription
	connector domain.Connector
	snapshot  *domain.Snapshot
	// sent says whether the command went out.
	sent   bool
	result domain.PluginActionResult
}

func (a *attempt) request() domain.PluginActionRequest {
	request := domain.PluginActionRequest{Action: a.command.Name, Params: a.command.Params}

	// One of another kind is nothing that the plugin could make sense of.
	if string(a.connector.Kind) == a.plugin {
		request.Connector, request.Config, request.Snapshot = a.connector, a.connector.Config, a.snapshot
		request.Connector.SealedSecret = ""
	}

	return request
}

// Execute has the plugin of a connector do something. Whatever comes of a request that makes sense,
// refusals included, goes into the audit log.
func (s *Connectors) Execute(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, command Command,
) (domain.PluginActionResult, error) {
	command, err := command.clean()
	if err != nil {
		return domain.PluginActionResult{}, err
	}

	// Someone who leaves the page takes nothing back, and what was done has to be recorded. The
	// server waits for that too before it ends.
	ctx = context.WithoutCancel(ctx)

	running, leave, ok := s.background.enter(ctx)
	if !ok {
		return domain.PluginActionResult{}, errStopping
	}
	defer leave()

	attempt := attempt{command: command}

	var missing error

	attempt.connector, attempt.snapshot, attempt.plugin, missing = s.find(running, id, command)
	if missing != nil && attempt.plugin == "" {
		return domain.PluginActionResult{}, missing
	}

	if err := s.describe(ctx, &attempt); err != nil {
		return domain.PluginActionResult{}, err
	}

	if err = missing; err == nil {
		err = s.execute(running, &attempt)
	}

	s.auditDone(ctx, domain.AuditFrom(client, &actor, attempt.about.AuditAction).
		On(domain.TargetConnector, id.String()).
		With(attempt.details(id, err)))

	// One that was refused did nothing, and one that only reads again is no news.
	if s.ark != nil && attempt.sent && !attempt.about.Harmless {
		s.ark.Raise(ctx, attempt.event(s.now(), err))
	}

	if err != nil {
		return domain.PluginActionResult{}, err
	}

	return attempt.result, nil
}

// describe finds who is to carry out the action, and what it is about.
func (s *Connectors) describe(ctx context.Context, attempt *attempt) error {
	manifest, _ := s.registry.Manifest(attempt.plugin)
	spec, known := manifest.Action(attempt.command.Name)

	executor, ok := ports.Capable[ports.ActionExecutor](s.registry, attempt.plugin, domain.CapabilityActions)
	if !ok || !known {
		return domain.ErrNotFound
	}

	attempt.manifest, attempt.spec, attempt.executor = manifest, spec, executor

	if describer, ok := executor.(ports.ActionDescriber); ok {
		var refused error

		if err := ports.Guarded(attempt.plugin, func() {
			attempt.about, refused = describer.DescribeAction(attempt.request())
		}); err != nil {
			s.log.Error(ctx, "cannot describe an action", "plugin", attempt.plugin, "error", err.Error())

			return domain.Invalid("the plugin does not understand this")
		}

		if refused != nil {
			return invalid(refused)
		}

		// Whatever else it says is no refusal, and is left to when it is tried.
		attempt.about.Refusal = refusal(attempt.about.Refusal, noSecret)
	} else {
		var params map[string]any
		// It is an object, as was checked.
		_ = json.Unmarshal(attempt.command.Params, &params)

		// Nobody knows which of the values are credentials.
		if len(params) > 0 {
			attempt.about.Details = map[string]any{"params": slices.Sorted(maps.Keys(params))}
		}
	}

	// A name of its own is for the plugins that come with The Ark, so that an entry says who it is from.
	if manifest.Source != domain.PluginBuiltin || !strings.HasPrefix(attempt.about.AuditAction, manifest.ID+".") {
		attempt.about.AuditAction = domain.AuditPluginAction(manifest.ID, spec.Name)
	}

	return nil
}

func (s *Connectors) execute(ctx context.Context, attempt *attempt) error {
	// What only makes the readings newer is as harmless as a poll, which a paused connector takes too.
	if !attempt.about.Harmless {
		allowed := false

		if err := ports.Guarded(attempt.plugin, func() {
			allowed = attempt.executor.ActionAllowed(attempt.spec.Name, attempt.connector.Config)
		}); err != nil {
			s.log.Error(ctx, "cannot tell whether an action is allowed", "plugin", attempt.plugin, "error", err.Error())

			return fmt.Errorf("%w: the plugin did not say whether this is allowed", domain.ErrConnectorFailed)
		}

		switch {
		case !attempt.connector.Enabled:
			return domain.ErrConnectorOff
		case !allowed || !gateOpen(attempt.spec, attempt.connector.Config):
			return attempt.off()
		case attempt.spec.RequiresConfirm && !attempt.command.Confirmed:
			return domain.Invalid("this has to be confirmed first")
		}
	}

	if attempt.about.Refusal != nil {
		return attempt.about.Refusal
	}

	var refused error

	attempt.sent = true

	result, err := call(ctx, s, attempt.connector, func(
		ctx context.Context, _ ports.ConnectorPlugin, cfg, secret json.RawMessage,
	) (domain.PluginActionResult, error) {
		request := attempt.request()
		request.Config, request.Secret = cfg, secret

		result, err := attempt.executor.ExecuteAction(ctx, request)
		refused = refusal(err, secret)

		result.Message = domain.CleanReason(HideSecret(result.Message, secret))
		credentials := credentialsIn(secret, attempt.manifest)
		attempt.about.Details = cleanDetails(attempt.about.Details, credentials)
		result.Details, result.Data = cleanDetails(result.Details, credentials), cleanData(result.Data, credentials)

		return result, err
	})
	attempt.result = result

	if err != nil && ctx.Err() != nil {
		return errStopping
	}

	// Nothing was done.
	if refused != nil {
		attempt.sent = false

		return refused
	}

	// Also after a failure: without an answer in time, it may have been done all the same.
	if s.pollable(attempt.connector.Kind) == nil {
		s.follow(ctx, attempt.connector.ID)
	}

	return err
}

// gateOpen looks at the switch that an action depends on by itself, for a plugin that forgets.
func gateOpen(spec domain.ActionSpec, config json.RawMessage) bool {
	if spec.ConfigGate == "" {
		return true
	}

	var fields map[string]any
	if err := json.Unmarshal(config, &fields); err != nil {
		return false
	}

	return fields[spec.ConfigGate] == true
}

func (a *attempt) off() error {
	if a.about.OffReason != "" {
		return &domain.ActionOffError{Reason: domain.CleanReason(a.about.OffReason)}
	}

	return &domain.ActionOffError{Reason: "this action is turned off for this connector"}
}

// refusal is what a plugin says instead of doing something, or nil if it tried.
func refusal(err error, secret json.RawMessage) error {
	var invalid *domain.InvalidError

	switch {
	case errors.As(err, &invalid):
		return domain.Invalid("%s", domain.CleanReason(HideSecret(invalid.Reason, secret)))
	case errors.Is(err, domain.ErrNotRead):
		return domain.ErrNotRead
	default:
		return nil
	}
}

// cleanDetails makes what a plugin says about an action fit for the audit log.
func cleanDetails(details map[string]any, secret json.RawMessage) map[string]any {
	raw, err := json.Marshal(details)
	if err != nil {
		return nil
	}

	var clean map[string]any
	// Whatever comes out of this is no object only if nothing went in.
	_ = json.Unmarshal(domain.MapTexts(raw, func(text string) string { return domain.CleanReason(HideSecret(text, secret)) }), &clean)

	return clean
}

// cleanData returns what a plugin found as an object without the credentials, and an empty one for
// anything else.
func cleanData(data, secret json.RawMessage) json.RawMessage {
	if len(data) > maxAnswerSize {
		return json.RawMessage("{}")
	}

	clean, err := domain.CleanObject(data)
	if err != nil {
		return json.RawMessage("{}")
	}

	return domain.MapTexts(clean, func(text string) string { return HideSecret(text, secret) })
}

// event is what there is to tell of an action that was tried.
func (a *attempt) event(at time.Time, err error) domain.ArkEvent {
	event := domain.ArkEvent{
		Kind: domain.ArkActionExecuted, At: at,
		Summary: fmt.Sprintf("%s on %s", a.spec.Label, a.connector.Name), Detail: a.result.Message,
	}

	if err != nil {
		event.Summary += " failed"
		event.Detail = reasonOf(err)
	}

	return event
}

func (a *attempt) details(id uuid.UUID, err error) map[string]any {
	details := map[string]any{}
	maps.Copy(details, a.about.Details)
	maps.Copy(details, a.result.Details)

	// Whatever a plugin says, these are what happened.
	details["connector_id"], details["connector_name"] = id.String(), a.connector.Name

	switch {
	case err == nil && a.result.Pending:
		details["result"] = "accepted"
	case err == nil:
		details["result"] = "done"
	case a.sent:
		details["result"], details["reason"] = "failed", reasonOf(err)
	default:
		details["result"], details["reason"] = "refused", domain.CleanReason(err.Error())
	}

	return details
}

// Query has the plugin of a connector look something up, which is shown once and not stored.
func (s *Connectors) Query(ctx context.Context, id uuid.UUID, command Command) (domain.PluginQueryResult, error) {
	command, err := command.clean()
	if err != nil {
		return domain.PluginQueryResult{}, err
	}

	connector, _, plugin, err := s.find(ctx, id, command)
	if err != nil {
		return domain.PluginQueryResult{}, err
	}

	manifest, _ := s.registry.Manifest(plugin)

	executor, ok := ports.Capable[ports.QueryExecutor](s.registry, plugin, domain.CapabilityQueries)
	if !ok || !manifest.HasQuery(command.Name) {
		return domain.PluginQueryResult{}, domain.ErrNotFound
	}

	var refused error

	result, err := call(ctx, s, connector, func(
		ctx context.Context, _ ports.ConnectorPlugin, cfg, secret json.RawMessage,
	) (domain.PluginQueryResult, error) {
		shown := connector
		shown.SealedSecret = ""

		result, err := executor.ExecuteQuery(ctx, domain.PluginQueryRequest{
			Query: command.Name, Params: command.Params, Connector: shown, Config: cfg, Secret: secret,
		})
		refused = refusal(err, secret)

		if err == nil && len(result.Data) > maxAnswerSize {
			err = errors.New("it answered with too much")
		}

		return domain.PluginQueryResult{Data: cleanData(result.Data, credentialsIn(secret, manifest))}, err
	})
	if refused != nil {
		return domain.PluginQueryResult{}, refused
	}

	return result, err
}
