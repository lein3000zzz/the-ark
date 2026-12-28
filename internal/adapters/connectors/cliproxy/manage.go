package cliproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// refreshTimeout is for asking about all quotas at once. What it does not get to, the next polls do.
const refreshTimeout = 17 * time.Second

// target is the account that an action is about.
type target struct {
	file  authFile
	label string
}

// reference names the account in the way that every action of the proxy takes. The name alone may
// stand for several accounts, and some of the actions do not go by the index alone.
func (t *target) reference() map[string]any {
	body := map[string]any{"name": cmp.Or(t.file.Name, t.file.ID)}
	if t.file.AuthIndex != "" {
		body["auth_index"] = string(t.file.AuthIndex)
	}

	return body
}

// Manage carries out a command. It reads the accounts first: that shows whether the key is right,
// and that the account is one that the proxy has.
func (d *Driver) Manage(
	ctx context.Context, cfg, secret json.RawMessage, command domain.ProxyCommand,
) (outcome domain.ProxyOutcome, err error) {
	if err := command.Validate(); err != nil {
		return outcome, err
	}

	s, list, err := d.begin(ctx, cfg, secret)
	if err != nil {
		return outcome, err
	}

	s.learn(list.files, nil, nil)

	about, err := s.find(list, command)
	if err != nil {
		return outcome, err
	}

	if about != nil {
		outcome.Account = about.label
	}

	// Nothing found to ask about would look as if there was nothing to ask about.
	if command.Action == domain.ProxyRefreshQuota && !list.known {
		return outcome, s.unlisted(list)
	}

	message, err := d.carryOut(ctx, s, list.files, command, about)
	outcome.Message = s.hider.clean(message)

	var invalid *domain.InvalidError
	if err == nil || errors.As(err, &invalid) {
		return outcome, err
	}

	return outcome, errors.New(s.explain(err))
}

func (s *session) unlisted(list listing) error {
	return fmt.Errorf("the accounts cannot be read: %s", s.explain(list.failure))
}

// find returns the account that a command names, or nil if it names none.
func (s *session) find(list listing, command domain.ProxyCommand) (*target, error) {
	if command.AuthIndex == "" && command.Name == "" {
		return nil, nil //nolint:nilnil // There is nothing to find.
	}

	if !list.known {
		return nil, s.unlisted(list)
	}

	at := slices.IndexFunc(list.files, func(file authFile) bool {
		return (command.AuthIndex == "" || string(file.AuthIndex) == command.AuthIndex) &&
			(command.Name == "" || file.Name == command.Name || file.ID == command.Name)
	})

	if at < 0 {
		return nil, domain.Invalid("the proxy has no such account")
	}

	return &target{file: list.files[at], label: s.readAccounts(list.files)[at].Label}, nil
}

// carryOut returns what there is to say about how it went, if anything.
func (d *Driver) carryOut(
	ctx context.Context, s *session, files []authFile, command domain.ProxyCommand, about *target,
) (string, error) {
	switch command.Action {
	case domain.ProxyRefreshQuota:
		return d.refreshQuota(ctx, s, files, about)
	case domain.ProxyRefreshModels:
		return d.refreshModels(ctx, s)
	case domain.ProxyResetCooldown:
		err := s.either(ctx, http.MethodPost, newManagementPath+"/routing/cooldown/reset", managementPath+"/reset-quota",
			map[string]string{"auth_index": command.AuthIndex}, nil)
		d.outdate(s, about)

		return "", err
	case domain.ProxyResetQuota:
		return d.resetQuota(ctx, s, command, about)
	case domain.ProxySetCredentialStatus:
		body := about.reference()
		body["disabled"] = *command.Disabled
		err := s.either(ctx, http.MethodPatch, newManagementPath+"/credentials/status", managementPath+"/auth-files/status", body, nil)
		// An account that is off serves nothing.
		d.models.drop(keyOf(s))

		return "", err
	case domain.ProxyVerifyCredential:
		return s.verify(ctx, about)
	case domain.ProxyRefreshCredentials:
		return s.refreshCredentials(ctx, files)
	case domain.ProxySetSwitch:
		return "", s.putSwitch(ctx, command.Switch, *command.Value)
	default:
		return "", domain.Invalid("there is no such action")
	}
}

// outdate has the next poll ask about the quota of an account again, as something was done to it.
func (d *Driver) outdate(s *session, about *target) {
	d.quotas.expire(keyOf(s), s.now, map[string]bool{string(about.file.AuthIndex): true})
}

func (d *Driver) resetQuota(ctx context.Context, s *session, command domain.ProxyCommand, about *target) (string, error) {
	var answer struct {
		Message string `json:"message"`
	}

	err := s.either(ctx, http.MethodPost, managementPath+"/quota/reset", "",
		quotaSource{index: command.AuthIndex, plugin: command.PluginID}.body(), &answer)

	// The newer address is that of a plugin, which therefore has to be known.
	if plugin := cmp.Or(command.PluginID, about.file.QuotaPluginID); errors.Is(err, errTooOld) && domain.ValidPluginID(plugin) {
		err = s.either(ctx, http.MethodDelete, newManagementPath+"/plugins/"+url.PathEscape(plugin)+
			"/quota?auth_index="+url.QueryEscape(command.AuthIndex), "", nil, &answer)
	}

	d.outdate(s, about)

	if rest.IsStatus(err, http.StatusNotImplemented) {
		return "", errors.New("nobody can reset the quota of this account: its provider has no way to do that")
	}

	return answer.Message, err
}

// refreshQuota asks about one account or all of them, however new the last answers are.
func (d *Driver) refreshQuota(ctx context.Context, s *session, files []authFile, about *target) (string, error) {
	labels := map[string]string{}
	for i, one := range s.readAccounts(files) {
		labels[string(files[i].AuthIndex)] = one.Label
	}

	if about != nil {
		files = []authFile{about.file}
	}

	plugins, err := s.fetchPlugins(ctx)
	if err != nil {
		// Without them the answers would be kept as those of someone else.
		return "", fmt.Errorf("the plugins cannot be read: %w", err)
	}

	sources := quotaSources(files, plugins.list())

	if len(sources) == 0 {
		if about != nil {
			return "", domain.Invalid("there is nobody to ask about the quota of this account")
		}

		return "There is no account whose quota can be asked for.", nil
	}

	indexes := map[string]bool{}
	for _, source := range sources {
		indexes[source.index] = true
	}

	d.quotas.expire(keyOf(s), s.now, indexes)

	asking, cancel := rest.WithTimeout(ctx, refreshTimeout)
	defer cancel()

	d.askQuotas(asking, s, sources)

	var (
		asked, waiting = map[string]bool{}, map[string]bool{}
		failed         []string
		reason         string
	)

	for _, source := range sources {
		known := d.quotas.get(quotaKey{proxy: keyOf(s), source: source})

		switch label := labels[source.index]; {
		case known.failure == "" && (known.tried.IsZero() || !known.due.IsZero()):
			waiting[source.index] = true
		case known.failure != "":
			reason = known.failure

			if !slices.Contains(failed, label) {
				failed = append(failed, label)
			}
		default:
			asked[source.index] = true
		}
	}

	if len(asked) == 0 && len(failed) > 0 {
		return "", fmt.Errorf("no answer about %s: %s", rest.List(failed), reason)
	}

	message := "Asked about " + rest.Count(len(asked), "account") + "."
	if len(failed) > 0 {
		message += " There was no answer about " + rest.List(failed) + "."
	}

	if len(waiting) > 0 {
		message += " " + rest.Count(len(waiting), "account") + " will be asked about with the next polls."
	}

	return message, nil
}

func (d *Driver) refreshModels(ctx context.Context, s *session) (string, error) {
	err := s.either(ctx, http.MethodPost, newManagementPath+"/models/refresh", "", nil, nil)
	d.models.drop(keyOf(s))

	if errors.Is(err, errTooOld) {
		return "This version of the proxy cannot load its catalogs again. What its accounts serve is read anew.", nil
	}

	return "", err
}

func (s *session) verify(ctx context.Context, about *target) (string, error) {
	var answer struct {
		Verified bool `json:"verified"`
	}

	if err := s.either(ctx, http.MethodPost, newManagementPath+"/credentials/verify", "", about.reference(), &answer); err != nil {
		return "", err
	}

	if !answer.Verified {
		return "", errors.New("the proxy could not confirm that this account works")
	}

	return "A request went through this account.", nil
}

// refreshCredentials renews the tokens of all accounts. The proxy calls that a success whatever
// became of the single ones.
func (s *session) refreshCredentials(ctx context.Context, files []authFile) (string, error) {
	var answer struct {
		Results []struct {
			ID      string `json:"id"`
			Success bool   `json:"success"`
			Error   string `json:"error"`
		} `json:"results"`
	}

	err := s.either(ctx, http.MethodPost, newManagementPath+"/credentials/refresh", managementPath+"/auth-files/refresh",
		map[string]bool{"all": true}, &answer)
	if err != nil {
		return "", err
	}

	labels := map[string]string{}
	for i, one := range s.readAccounts(files) {
		labels[files[i].ID] = one.Label
	}

	var (
		failed []string
		reason string
	)

	for _, one := range answer.Results {
		if !one.Success {
			failed = append(failed, cmp.Or(labels[one.ID], s.hider.clean(one.ID)))
			reason = cmp.Or(reason, message(one.Error))
		}
	}

	switch {
	case len(answer.Results) == 0:
		return "There is no account whose token can be renewed.", nil
	case len(failed) == len(answer.Results):
		return "", fmt.Errorf("no token could be renewed: %s", reason)
	case len(failed) > 0:
		return fmt.Sprintf("Renewed %d of %s. It did not work for %s: %s", len(answer.Results)-len(failed),
			rest.Count(len(answer.Results), "token"), rest.List(failed), reason), nil
	default:
		return "Renewed " + rest.Count(len(answer.Results), "token") + ".", nil
	}
}
