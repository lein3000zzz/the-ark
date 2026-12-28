package alerts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const (
	// linkLifetime is how long someone has to open the chat.
	linkLifetime  = 10 * time.Minute
	linkCodeSize  = 32
	maxSecretSize = 16 * 1024

	secretUnreadable = "the saved credentials cannot be read, enter them again"
)

// secretContext ties encrypted credentials to their channel.
func secretContext(id uuid.UUID) string { return "alert-channel/" + id.String() + "/secret" }

// ChannelInput is a channel as an admin enters it.
type ChannelInput struct {
	Name    string
	Enabled bool
	Config  json.RawMessage
	// Secret is the credentials. A field that is empty or missing keeps the saved one, and one that is
	// null removes it.
	Secret json.RawMessage
}

// ChannelView is a channel as an admin sees it.
type ChannelView struct {
	domain.AlertChannel

	// SecretFields are the names of the credentials that are saved.
	SecretFields []string
	// Linkable says that the channel writes to a chat that someone has to open, and Chat which one that
	// is, or nil.
	Linkable bool
	Chat     *domain.AlertChat
}

func (s *Service) view(channel domain.AlertChannel) ChannelView {
	view := ChannelView{AlertChannel: channel, SecretFields: []string{}}

	// That it cannot listen stays true, however well it sends.
	if trouble := s.trouble(channel.ID); trouble != "" {
		view.LastError = trouble
	}

	if secret, err := s.open(channel); err == nil {
		var fields map[string]any

		// It was an object when it was sealed.
		_ = json.Unmarshal(secret, &fields)

		view.SecretFields = append(view.SecretFields, slices.Sorted(maps.Keys(fields))...)
	}

	if linker, ok := s.linker(channel.Kind); ok {
		view.Linkable = true

		if chat, linked := linker.LinkedTo(channel.Config); linked {
			view.Chat = &chat
		}
	}

	return view
}

func (s *Service) linker(kind string) (ports.AlertChannelLinker, bool) {
	plugin, ok := s.registry.AlertChannel(kind)
	if !ok {
		return nil, false
	}

	linker, ok := plugin.(ports.AlertChannelLinker)

	return linker, ok
}

// Channels lists the channels, the oldest first.
func (s *Service) Channels(ctx context.Context) ([]ChannelView, error) {
	channels, err := s.store.AlertChannels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}

	views := make([]ChannelView, len(channels))
	for i, channel := range channels {
		views[i] = s.view(channel)
	}

	return views, nil
}

// ChannelKinds are the plugins that there can be channels of.
func (s *Service) ChannelKinds() []domain.PluginManifest {
	kinds := []domain.PluginManifest{}

	for _, manifest := range s.registry.Manifests() {
		if _, ok := s.registry.AlertChannel(manifest.ID); ok {
			kinds = append(kinds, manifest)
		}
	}

	return kinds
}

func (s *Service) open(channel domain.AlertChannel) (json.RawMessage, error) {
	if !channel.HasSecret() {
		return json.RawMessage("{}"), nil
	}

	secret, err := s.vault.Open(channel.SealedSecret, secretContext(channel.ID))
	if err != nil {
		return nil, domain.Invalid("%s", secretUnreadable)
	}

	return json.RawMessage(secret), nil
}

// checkChannel returns a channel ready to be stored, and its plugin. What linking has filled in is taken
// from the one before, whatever the new one says.
func (s *Service) checkChannel(channel domain.AlertChannel, before json.RawMessage) (domain.AlertChannel, ports.AlertChannelPlugin, error) {
	channel, err := channel.Normalize()
	if err != nil {
		return domain.AlertChannel{}, nil, err
	}

	plugin, ok := s.registry.AlertChannel(channel.Kind)
	if !ok {
		return domain.AlertChannel{}, nil, domain.Invalid("this version cannot send to %s", channel.Kind)
	}

	if linker, ok := plugin.(ports.AlertChannelLinker); ok {
		if channel.Config, err = replaceFields(channel.Config, before, linker.LinkFields()); err != nil {
			return domain.AlertChannel{}, nil, err
		}
	}

	var config map[string]any
	if err := json.Unmarshal(channel.Config, &config); err != nil {
		return domain.AlertChannel{}, nil, domain.Invalid("the channel's config must be an object")
	}

	if err := telemetry.RefuseCredentials(config); err != nil {
		return domain.AlertChannel{}, nil, err
	}

	return channel, plugin, invalid(plugin.ValidateConfig(channel.Config))
}

// replaceFields puts the fields of one object into another, and takes out those that are not there.
func replaceFields(config, from json.RawMessage, fields []string) (json.RawMessage, error) {
	var into, source map[string]json.RawMessage

	if err := json.Unmarshal(config, &into); err != nil {
		return nil, domain.Invalid("the channel's config must be an object")
	}

	if len(from) > 0 {
		if err := json.Unmarshal(from, &source); err != nil {
			return nil, fmt.Errorf("decode channel: %w", err)
		}
	}

	for _, field := range fields {
		delete(into, field)

		if value, ok := source[field]; ok {
			into[field] = value
		}
	}

	raw, err := json.Marshal(into)
	if err != nil {
		return nil, fmt.Errorf("encode channel: %w", err)
	}

	return domain.CleanObject(raw)
}

// invalid makes what a plugin says about its input an error for the person who sent it.
func invalid(err error) error {
	var known *domain.InvalidError
	if err == nil || errors.As(err, &known) {
		return err
	}

	return domain.Invalid("%s", domain.CleanReason(err.Error()))
}

// mergeSecret puts what was entered over the saved credentials, and says whether that changed anything.
func mergeSecret(saved, entered json.RawMessage) (merged json.RawMessage, changed bool, err error) {
	var next, fresh map[string]any

	if err := json.Unmarshal(saved, &next); err != nil {
		return nil, false, fmt.Errorf("decode credentials: %w", err)
	}

	if text := string(entered); text == "" || text == "null" {
		return saved, false, nil
	}

	cleaned, err := domain.CleanObject(entered)
	if err != nil || json.Unmarshal(cleaned, &fresh) != nil {
		return nil, false, domain.Invalid("the channel's secret must be an object")
	}

	for key, value := range fresh {
		switch was, known := next[key]; {
		case value == nil && known:
			delete(next, key)

			changed = true
		case value == nil, value == "", known && was == value:
		default:
			next[key], changed = value, true
		}
	}

	if merged, err = json.Marshal(next); err != nil {
		return nil, false, domain.Invalid("the channel's secret must be an object")
	}

	if len(merged) > maxSecretSize {
		return nil, false, domain.Invalid("the channel's secret must be at most %d KiB", maxSecretSize/1024)
	}

	return merged, changed, nil
}

func (s *Service) sealSecret(channel *domain.AlertChannel, plugin ports.AlertChannelPlugin, secret json.RawMessage) error {
	if err := invalid(plugin.ValidateSecret(secret)); err != nil {
		return err
	}

	if string(secret) == "{}" {
		channel.SealedSecret = ""

		return nil
	}

	sealed, err := s.vault.Seal(string(secret), secretContext(channel.ID))
	if err != nil {
		return fmt.Errorf("encrypt credentials: %w", err)
	}

	channel.SealedSecret = sealed

	return nil
}

// CreateChannel stores a new channel.
func (s *Service) CreateChannel(
	ctx context.Context, client domain.Client, actor uuid.UUID, kind string, in ChannelInput,
) (ChannelView, error) {
	now := s.now().UTC()

	channel, plugin, err := s.checkChannel(domain.AlertChannel{
		ID: uuid.New(), Kind: kind, Name: in.Name, Enabled: in.Enabled, Config: in.Config, CreatedAt: now, UpdatedAt: now,
	}, nil)
	if err != nil {
		return ChannelView{}, err
	}

	secret, _, err := mergeSecret(json.RawMessage("{}"), in.Secret)
	if err != nil {
		return ChannelView{}, err
	}

	if err := s.sealSecret(&channel, plugin, secret); err != nil {
		return ChannelView{}, err
	}

	err = s.locked(ctx, func(tx ports.Store) error {
		if err := addChannel(ctx, tx, channel); err != nil {
			return err
		}

		return addAudit(ctx, tx, auditChannel(domain.AuditFrom(client, &actor, domain.AuditAlertChannelCreated), channel))
	})
	if err != nil {
		return ChannelView{}, err
	}

	s.channelsChanged(ctx)

	return s.view(channel), nil
}

func addChannel(ctx context.Context, tx ports.Store, channel domain.AlertChannel) error {
	all, err := tx.AlertChannels(ctx)
	if err != nil {
		return fmt.Errorf("list channels: %w", err)
	}

	if len(all) >= domain.MaxAlertChannels {
		return domain.Invalid("there can be at most %d channels", domain.MaxAlertChannels)
	}

	if err := tx.CreateAlertChannel(ctx, channel); err != nil {
		return fmt.Errorf("store channel: %w", err)
	}

	return nil
}

func auditChannel(entry domain.AuditEntry, channel domain.AlertChannel) domain.AuditEntry {
	return entry.On(domain.TargetAlertChannel, channel.ID.String()).With(map[string]any{
		"kind": channel.Kind, "name": channel.Name, "enabled": channel.Enabled, "has_secret": channel.HasSecret(),
	})
}

// leadsElsewhere says whether a config has credentials go to somebody else than another one. The channels
// that come with The Ark have no address in their config.
func leadsElsewhere(plugin ports.AlertChannelPlugin, before, after json.RawMessage) bool {
	endpoint, ok := plugin.(ports.ConnectorEndpoint)

	return ok && endpoint.Endpoint(before) != endpoint.Endpoint(after)
}

// UpdateChannel replaces the settings of a channel. With other credentials, a chat has to be linked
// again: it may not know whoever writes to it now.
func (s *Service) UpdateChannel(
	ctx context.Context, client domain.Client, actor, id uuid.UUID, in ChannelInput,
) (ChannelView, error) {
	var saved domain.AlertChannel

	err := s.locked(ctx, func(tx ports.Store) error {
		before, err := tx.AlertChannel(ctx, id)
		if err != nil {
			return fmt.Errorf("read channel: %w", err)
		}

		current, err := s.open(before)
		if err != nil {
			// What cannot be read any more can only be replaced.
			current = json.RawMessage("{}")
		}

		secret, renewed, err := mergeSecret(current, in.Secret)
		if err != nil {
			return err
		}

		linked := before.Config
		if renewed {
			linked = nil
		}

		next := before
		next.Name, next.Enabled, next.Config, next.UpdatedAt = in.Name, in.Enabled, in.Config, s.now().UTC()

		next, plugin, err := s.checkChannel(next, linked)
		if err != nil {
			return err
		}

		// Those that are saved are only for where they were entered for.
		if leadsElsewhere(plugin, before.Config, next.Config) {
			if secret, _, err = mergeSecret(json.RawMessage("{}"), in.Secret); err != nil {
				return err
			}
		}

		if err := s.sealSecret(&next, plugin, secret); err != nil {
			return err
		}

		if err := tx.UpdateAlertChannel(ctx, next); err != nil {
			return fmt.Errorf("store channel: %w", err)
		}

		if err := tx.NoteAlertChannel(ctx, id, "", nil); err != nil {
			return fmt.Errorf("store channel: %w", err)
		}

		saved, saved.LastError = next, ""

		return addAudit(ctx, tx, auditChannel(domain.AuditFrom(client, &actor, domain.AuditAlertChannelUpdated), saved))
	})
	if err != nil {
		return ChannelView{}, err
	}

	s.channelsChanged(ctx)

	return s.view(saved), nil
}

// DeleteChannel removes a channel, and what was still to be sent to it. A rule that was for it alone goes
// to every channel from then on: better in the wrong place than nowhere.
func (s *Service) DeleteChannel(ctx context.Context, client domain.Client, actor, id uuid.UUID) error {
	err := s.locked(ctx, func(tx ports.Store) error {
		channel, err := tx.AlertChannel(ctx, id)
		if err != nil {
			return fmt.Errorf("read channel: %w", err)
		}

		if err := tx.DeleteAlertChannel(ctx, id); err != nil {
			return fmt.Errorf("delete channel: %w", err)
		}

		rules, err := tx.AlertRules(ctx)
		if err != nil {
			return fmt.Errorf("list rules: %w", err)
		}

		for _, rule := range rules {
			if !slices.Contains(rule.ChannelIDs, id) {
				continue
			}

			rule.ChannelIDs = slices.DeleteFunc(slices.Clone(rule.ChannelIDs), func(other uuid.UUID) bool { return other == id })

			if err := tx.UpdateAlertRule(ctx, rule); err != nil {
				return fmt.Errorf("store rule: %w", err)
			}
		}

		return addAudit(ctx, tx, auditChannel(domain.AuditFrom(client, &actor, domain.AuditAlertChannelDeleted), channel))
	})
	if err != nil {
		return err
	}

	s.channelsChanged(ctx)

	return nil
}

// TestChannel sends a test, and returns what the channel said. An error that is a domain.InvalidError or
// anything else but domain.ErrNotFound says why it did not work.
func (s *Service) TestChannel(ctx context.Context, id uuid.UUID) (result ports.TestResult, failure, err error) {
	channel, err := s.store.AlertChannel(ctx, id)
	if err != nil {
		return ports.TestResult{}, nil, fmt.Errorf("read channel: %w", err)
	}

	result, failure = callChannel(ctx, s, channel, func(ctx context.Context, plugin ports.AlertChannelPlugin, secret []byte) (ports.TestResult, error) {
		result, err := plugin.Test(ctx, channel.Config, secret)
		result.Message = domain.CleanReason(telemetry.HideSecret(result.Message, secret))

		return result, err
	})

	// How it went is worth keeping, also when nobody waits for it any more.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()

	if failure != nil {
		return ports.TestResult{}, failure, s.troubled(ctx, channel, failure)
	}

	if err := s.store.NoteAlertChannel(ctx, id, "", nil); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return result, nil, fmt.Errorf("store channel: %w", err)
	}

	s.changed()

	return result, nil, nil
}

// Link is what someone opens to link a chat.
type Link struct {
	URL       string
	ExpiresAt time.Time
}

// LinkChannel makes an address that links the chat of whoever opens it, once.
func (s *Service) LinkChannel(ctx context.Context, id uuid.UUID) (Link, error) {
	channel, err := s.store.AlertChannel(ctx, id)
	if err != nil {
		return Link{}, fmt.Errorf("read channel: %w", err)
	}

	linker, ok := s.linker(channel.Kind)
	if !ok {
		return Link{}, domain.Invalid("nothing has to be linked to this channel")
	}

	if !channel.Enabled {
		return Link{}, domain.Invalid("turn the channel on first, as it does not listen otherwise")
	}

	raw := make([]byte, linkCodeSize)
	if _, err := rand.Read(raw); err != nil {
		return Link{}, fmt.Errorf("make code: %w", err)
	}

	type invitation struct {
		link   string
		config json.RawMessage
	}

	code := base64.RawURLEncoding.EncodeToString(raw)

	made, err := callChannel(ctx, s, channel, func(ctx context.Context, _ ports.AlertChannelPlugin, secret []byte) (invitation, error) {
		link, config, err := linker.Invite(ctx, channel.Config, secret, code)

		return invitation{link: link, config: config}, err
	})
	if err != nil {
		return Link{}, invalid(err)
	}

	now := s.now().UTC()
	token := domain.AlertLinkToken{TokenHash: hashCode(code), ChannelID: id, CreatedAt: now, ExpiresAt: now.Add(linkLifetime)}

	err = s.locked(ctx, func(tx ports.Store) error {
		current, err := tx.AlertChannel(ctx, id)
		if err != nil {
			return fmt.Errorf("read channel: %w", err)
		}

		// Changed while the other side was asked.
		if current.SealedSecret != channel.SealedSecret || string(current.Config) != string(channel.Config) {
			return domain.ErrChanged
		}

		current.Config, current.UpdatedAt = made.config, now

		if err := tx.UpdateAlertChannel(ctx, current); err != nil {
			return fmt.Errorf("store channel: %w", err)
		}

		if err := tx.AddAlertLinkToken(ctx, token); err != nil {
			return fmt.Errorf("store link: %w", err)
		}

		return nil
	})
	if err != nil {
		return Link{}, err
	}

	s.channelsChanged(ctx)

	return Link{URL: made.link, ExpiresAt: token.ExpiresAt}, nil
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))

	return hex.EncodeToString(sum[:])
}

// UnlinkChannel has a channel forget its chat.
func (s *Service) UnlinkChannel(ctx context.Context, client domain.Client, actor, id uuid.UUID) (ChannelView, error) {
	channel, err := s.setChat(ctx, id, nil, domain.AuditFrom(client, &actor, domain.AuditAlertChannelParted))
	if err != nil {
		return ChannelView{}, err
	}

	return s.view(channel), nil
}

// unlink has a channel forget the chat that is gone, unless another one was linked in the meantime.
func (s *Service) unlink(ctx context.Context, used domain.AlertChannel, reason string) error {
	entry := domain.AuditFrom(domain.Client{}, nil, domain.AuditAlertChannelParted)

	_, err := s.setChat(ctx, used.ID, nil, entry.With(map[string]any{"reason": reason}), func(tx ports.Store) error {
		current, err := tx.AlertChannel(ctx, used.ID)
		if err != nil {
			return fmt.Errorf("read channel: %w", err)
		}

		linker, ok := s.linker(used.Kind)
		if !ok {
			return domain.ErrNotFound
		}

		now, linked := linker.LinkedTo(current.Config)
		if gone, _ := linker.LinkedTo(used.Config); !linked || now.ID != gone.ID {
			return domain.ErrNotFound
		}

		return nil
	})

	return err
}

// setChat links a chat to a channel or, without one, unlinks it. before may refuse that.
func (s *Service) setChat(
	ctx context.Context, id uuid.UUID, chat *domain.AlertChat, entry domain.AuditEntry, before ...func(tx ports.Store) error,
) (domain.AlertChannel, error) {
	var channel domain.AlertChannel

	err := s.locked(ctx, func(tx ports.Store) error {
		var err error
		if channel, err = tx.AlertChannel(ctx, id); err != nil {
			return fmt.Errorf("read channel: %w", err)
		}

		linker, ok := s.linker(channel.Kind)
		if !ok {
			return domain.Invalid("nothing has to be linked to this channel")
		}

		for _, check := range before {
			if err := check(tx); err != nil {
				return err
			}
		}

		if chat != nil {
			channel.Config, err = linker.Linked(channel.Config, *chat)
		} else {
			channel.Config, err = linker.Unlinked(channel.Config)
		}

		if err != nil {
			return fmt.Errorf("link chat: %w", err)
		}

		channel.UpdatedAt = s.now().UTC()

		if err := tx.UpdateAlertChannel(ctx, channel); err != nil {
			return fmt.Errorf("store channel: %w", err)
		}

		details := map[string]any{"kind": channel.Kind, "name": channel.Name}
		maps.Copy(details, entry.Metadata)

		return addAudit(ctx, tx, entry.On(domain.TargetAlertChannel, id.String()).With(details))
	})
	if err != nil {
		return domain.AlertChannel{}, err
	}

	s.channelsChanged(ctx)

	return channel, nil
}

func (s *Service) channelsChanged(ctx context.Context) {
	s.changed()
	s.listen(ctx)
	poke(s.wake)
}

// listen tells the plugins which channels to listen to, while the service runs.
func (s *Service) listen(ctx context.Context) {
	s.listening.Lock()
	defer s.listening.Unlock()

	if !s.running {
		return
	}

	// Whoever changed a channel may be gone by now, which changes nothing about it.
	ctx = context.WithoutCancel(ctx)

	channels, err := s.store.AlertChannels(ctx)
	if err != nil {
		s.log.Error(ctx, "cannot tell which channels to listen to", logging.Err(err))

		return
	}

	for _, manifest := range s.ChannelKinds() {
		listener, ok := s.listener(manifest.ID)
		if !ok {
			continue
		}

		wanted := []domain.AlertChannelRuntime{}

		s.forgetTroubles(channels, manifest.ID)

		for _, channel := range channels {
			if channel.Kind != manifest.ID || !channel.Enabled {
				continue
			}

			secret, err := s.open(channel)
			if err != nil || !channel.HasSecret() {
				continue
			}

			wanted = append(wanted, domain.AlertChannelRuntime{ID: channel.ID, Config: channel.Config, Secret: secret})
		}

		if err := ports.Guarded(manifest.ID, func() { listener.Listen(ctx, wanted, s) }); err != nil {
			s.log.Error(ctx, "a channel cannot listen", "kind", manifest.ID)
		}
	}
}

func (s *Service) listener(kind string) (ports.AlertChannelListener, bool) {
	plugin, ok := s.registry.AlertChannel(kind)
	if !ok {
		return nil, false
	}

	listener, ok := plugin.(ports.AlertChannelListener)

	return listener, ok
}

func (s *Service) stopListening() {
	s.listening.Lock()
	s.running = false
	s.listening.Unlock()

	// Without the lock, as what is being answered may still change a channel.
	for _, manifest := range s.ChannelKinds() {
		if listener, ok := s.listener(manifest.ID); ok {
			listener.Close()
		}
	}
}

// ReceiveWebhook passes on a call of the other side of a channel. Whatever is wrong with it, there is
// nothing there.
func (s *Service) ReceiveWebhook(ctx context.Context, kind string, id uuid.UUID, token string, body []byte) error {
	plugin, ok := s.registry.AlertChannel(kind)
	if !ok {
		return domain.ErrNotFound
	}

	receiver, ok := plugin.(ports.AlertWebhookReceiver)
	if !ok {
		return domain.ErrNotFound
	}

	return receiver.ReceiveWebhook(ctx, id, token, body)
}
