package telemetry

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// ManageProxy carries out a command on a CLIProxyAPI. Whatever comes of a command that makes sense,
// refusals included, goes into the audit log.
func (s *Connectors) ManageProxy(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, command domain.ProxyCommand,
) (domain.ProxyOutcome, error) {
	if err := command.Validate(); err != nil {
		return domain.ProxyOutcome{}, err
	}

	// As with power actions: nobody takes a command back by leaving the page, and the server waits
	// for the audit log before it ends.
	ctx = context.WithoutCancel(ctx)

	running, leave, ok := s.background.enter(ctx)
	if !ok {
		return domain.ProxyOutcome{}, errStopping
	}
	defer leave()

	attempt := proxyAttempt{command: command}
	err := s.manageProxy(running, id, &attempt)

	s.auditDone(ctx, domain.AuditFrom(client, &actor, domain.AuditCLIProxyAction+string(command.Action)).
		On(domain.TargetConnector, id.String()).
		With(attempt.details(id, err)))

	if err != nil {
		return domain.ProxyOutcome{}, err
	}

	return attempt.outcome, nil
}

// proxyAttempt is what is known of a command so far.
type proxyAttempt struct {
	command   domain.ProxyCommand
	connector string
	outcome   domain.ProxyOutcome
	// sent says whether the command went out.
	sent bool
}

func (s *Connectors) manageProxy(ctx context.Context, id uuid.UUID, attempt *proxyAttempt) error {
	connector, manager, err := s.proxy(ctx, id)
	attempt.connector = connector.Name

	if err != nil {
		return err
	}

	// What only makes the readings newer is as harmless as a poll, which a paused connector takes
	// too.
	if attempt.command.Action.Guarded() {
		switch {
		case !connector.Enabled:
			return domain.ErrConnectorOff
		case !manager.ManagementAllowed(connector.Config):
			return domain.ErrManageOff
		}
	}

	var refused *domain.InvalidError

	attempt.sent = true
	attempt.outcome, err = call(ctx, s, connector, func(
		ctx context.Context, _ ports.ConnectorDriver, cfg, secret json.RawMessage,
	) (domain.ProxyOutcome, error) {
		outcome, err := manager.Manage(ctx, cfg, secret, attempt.command)
		outcome.Account = domain.CleanReason(hideSecret(outcome.Account, secret))
		outcome.Message = domain.CleanReason(hideSecret(outcome.Message, secret))
		errors.As(err, &refused)

		return outcome, err
	})

	if err != nil && ctx.Err() != nil {
		return errStopping
	}

	// The proxy does not have what it was asked for, so nothing was done.
	if refused != nil {
		attempt.sent = false

		return refused
	}

	// Also after a failure: without an answer in time, it may have been done all the same.
	s.follow(ctx, id)

	return err
}

func (a *proxyAttempt) details(id uuid.UUID, err error) map[string]any {
	details := map[string]any{
		"connector_id":   id.String(),
		"connector_name": a.connector,
		"result":         "done",
	}

	for name, value := range map[string]string{
		"account": a.outcome.Account, "auth_index": a.command.AuthIndex, "name": a.command.Name,
		"plugin_id": a.command.PluginID, "key": string(a.command.Switch),
	} {
		if value != "" {
			details[name] = value
		}
	}

	if a.command.Disabled != nil {
		details["disabled"] = *a.command.Disabled
	}

	if a.command.Value != nil {
		details["value"] = *a.command.Value
	}

	switch {
	case err == nil:
	case a.sent:
		details["result"], details["reason"] = "failed", reasonOf(err)
	default:
		details["result"], details["reason"] = "refused", domain.CleanReason(err.Error())
	}

	return details
}

// proxy returns a connector that leads to a CLIProxyAPI, and what looks after it. The connector is
// returned also when it leads to something else.
func (s *Connectors) proxy(ctx context.Context, id uuid.UUID) (domain.Connector, ports.CLIProxyManager, error) {
	connector, _, err := s.Get(ctx, id)
	if err != nil {
		return domain.Connector{}, nil, err
	}

	driver, _ := s.registry.Driver(connector.Kind)

	manager, ok := driver.(ports.CLIProxyManager)
	if !ok {
		return connector, nil, domain.Invalid("this connector does not lead to a CLIProxyAPI")
	}

	return connector, manager, nil
}

// readProxy asks a CLIProxyAPI for something that is shown once, and not stored.
func readProxy[T any](
	ctx context.Context, s *Connectors, id uuid.UUID,
	read func(ctx context.Context, manager ports.CLIProxyManager, cfg, secret json.RawMessage) (T, error),
) (found T, err error) {
	connector, manager, err := s.proxy(ctx, id)
	if err != nil {
		return found, err
	}

	return call(ctx, s, connector, func(ctx context.Context, _ ports.ConnectorDriver, cfg, secret json.RawMessage) (T, error) {
		return read(ctx, manager, cfg, secret)
	})
}

// ProxyLogs reads a part of a proxy's log.
func (s *Connectors) ProxyLogs(ctx context.Context, id uuid.UUID, query domain.ProxyLogQuery) (domain.ProxyLogs, error) {
	if err := query.Validate(); err != nil {
		return domain.ProxyLogs{}, err
	}

	return readProxy(ctx, s, id, func(
		ctx context.Context, manager ports.CLIProxyManager, cfg, secret json.RawMessage,
	) (domain.ProxyLogs, error) {
		return manager.Logs(ctx, cfg, secret, query)
	})
}

// ProxyErrorLogs lists what a proxy has written down about requests that failed.
func (s *Connectors) ProxyErrorLogs(ctx context.Context, id uuid.UUID) ([]domain.ProxyErrorLog, error) {
	return readProxy(ctx, s, id, func(
		ctx context.Context, manager ports.CLIProxyManager, cfg, secret json.RawMessage,
	) ([]domain.ProxyErrorLog, error) {
		return manager.ErrorLogs(ctx, cfg, secret)
	})
}

// ProxyErrorLog reads one of them.
func (s *Connectors) ProxyErrorLog(ctx context.Context, id uuid.UUID, name string) (domain.ProxyErrorText, error) {
	if !domain.ValidProxyErrorLog(name) {
		return domain.ProxyErrorText{}, domain.Invalid("this is not the name of an error log")
	}

	return readProxy(ctx, s, id, func(
		ctx context.Context, manager ports.CLIProxyManager, cfg, secret json.RawMessage,
	) (domain.ProxyErrorText, error) {
		return manager.ErrorLog(ctx, cfg, secret, name)
	})
}
