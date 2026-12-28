package alerts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

// siren is a channel plugin without anything that only those that come with The Ark have. It has an
// address in its config.
type siren struct {
	fail  error
	sent  []domain.AlertMessage
	given []string
}

func (*siren) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: "siren", Name: "Siren", Category: domain.PluginAlertChannel, Source: domain.PluginExternal,
		Capabilities: []domain.PluginCapability{domain.CapabilityAlertSend},
	}
}

func (*siren) ValidateConfig(json.RawMessage) error { return nil }

func (*siren) ValidateSecret(raw json.RawMessage) error {
	if string(raw) == "{}" {
		return domain.Invalid("a key is needed")
	}

	return nil
}

func (*siren) Endpoint(cfg json.RawMessage) string { return string(cfg) }

func (s *siren) Test(_ context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	s.given = append(s.given, string(cfg)+string(secret))

	return ports.TestResult{}, s.fail
}

func (s *siren) Send(_ context.Context, _, _ json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error) {
	if s.fail != nil {
		return nil, s.fail
	}

	s.sent = append(s.sent, message)

	return nil, nil //nolint:nilnil // There is nothing to refer to.
}

func (f *fixture) siren(plugin *siren) alerts.ChannelView {
	f.t.Helper()
	require.NoError(f.t, f.registry.Register(plugin))

	channel, err := f.CreateChannel(f.t.Context(), domain.Client{}, f.actor(), "siren", alerts.ChannelInput{
		Name: "Siren", Enabled: true, Config: json.RawMessage(`{"server":"https://a.example.com"}`), Secret: json.RawMessage(`{"key":"hunter2"}`),
	})
	require.NoError(f.t, err)

	return channel
}

// An external plugin is away for a moment whenever it is started again, and what happens then still has to
// be told.
func TestNothingIsLostWhileAChannelIsAway(t *testing.T) {
	t.Parallel()

	f, plugin := newFixture(t), &siren{}
	f.siren(plugin)
	f.downRule(domain.SeverityCritical)

	require.True(t, f.registry.Unregister("siren"))
	f.breakDown(f.bookmark("films"))
	f.settle()
	require.Len(t, f.pending(), 1)

	require.NoError(t, f.registry.Register(plugin))
	f.wait(time.Hour)
	f.sent()
	require.Len(t, plugin.sent, 1)
	assert.Empty(t, f.pending())
}

// The same for a connector: that its plugin is away says nothing about the system.
func TestWhatIsKnownStaysWhileAPluginIsAway(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		installed, enabled bool
		firing             int
	}{
		"starting again": {true, true, 1}, "turned off": {true, false, 0}, "gone": {false, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
			f.rule(domain.AlertRule{Name: "Silence", Type: domain.RuleNoData, SourceKind: domain.SourceConnector})

			home := f.connector("Home")

			for range 4 {
				f.poll(home, domain.StatusOK, state("node.online", "pve-1", false))
				f.wait(time.Minute)
			}

			require.Len(t, f.firing(), 1)

			if test.installed {
				require.NoError(t, f.store.CreateInstalledPlugin(t.Context(), domain.InstalledPlugin{
					ID: "proxmox", Enabled: test.enabled, InstalledAt: f.clock(),
				}))
			}

			require.True(t, f.registry.Unregister("proxmox"))
			f.wait(time.Hour)
			f.tick()
			assert.Len(t, f.firing(), test.firing, "and nobody complains about the silence")

			require.NoError(t, f.registry.Register(lab{memstore.NewDriver("proxmox")}))
			f.poll(home, domain.StatusOK, state("node.online", "pve-1", true))
			assert.Empty(t, f.firing())
		})
	}
}

// A plugin that could not say what it finds did not say that there is nothing.
func TestSignalsThatCannotBeRead(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.channel("pager", "Mine")
	rule := f.rule(domain.AlertRule{Type: domain.RuleStatus, SourceKind: domain.SourceConnector, SignalKey: "node.online"})
	home := f.connector("Home")

	f.poll(home, domain.StatusOK, state("node.online", "pve-1", false))
	f.wait(time.Second)
	f.pollRaw(home, domain.StatusOK, json.RawMessage(`{"Panic":true}`))
	assert.Equal(t, domain.PhasePending, f.phase(rule.ID, "pve-1"), "it goes on counting")

	for range 4 {
		f.wait(time.Minute)
		f.poll(home, domain.StatusOK, state("node.online", "pve-1", false))
	}

	require.Len(t, f.firing(), 1)
	f.settle()

	f.wait(time.Hour)
	f.pollRaw(home, domain.StatusOK, json.RawMessage(`{"Panic":true}`))
	assert.Len(t, f.firing(), 1)
	assert.Empty(t, f.settle())
}

func TestAChannelWithoutChatsSaysWhatIsWrong(t *testing.T) {
	t.Parallel()

	f, plugin := newFixture(t), &siren{}
	channel := f.siren(plugin)
	plugin.fail = fmt.Errorf("%w: it was blocked", domain.ErrChatGone)

	_, failure, err := f.TestChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	require.ErrorIs(t, failure, domain.ErrChatGone)

	saved, err := f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Contains(t, saved.LastError, "it was blocked")
}

// Saved credentials are for where they were entered for.
func TestAChannelThatLeadsElsewhere(t *testing.T) {
	t.Parallel()

	f, plugin := newFixture(t), &siren{}
	channel := f.siren(plugin)

	update := func(server, secret string) error {
		_, err := f.UpdateChannel(t.Context(), domain.Client{}, f.actor(), channel.ID, alerts.ChannelInput{
			Name: "Siren", Enabled: true, Config: json.RawMessage(`{"server":"` + server + `"}`), Secret: json.RawMessage(secret),
		})

		return err
	}

	require.NoError(t, update("https://a.example.com", `{}`), "it leads to the same place")
	require.ErrorContains(t, update("https://b.example.com", `{}`), "a key is needed")
	require.NoError(t, update("https://b.example.com", `{"key":"another"}`))

	_, _, err := f.TestChannel(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{`{"server":"https://b.example.com"}{"key":"another"}`}, plugin.given)

	// Nor does a file take them along.
	saved, err := f.store.AlertChannel(t.Context(), channel.ID)
	require.NoError(t, err)

	saved.Config = json.RawMessage(`{"server":"https://c.example.com"}`)

	var incomplete []string

	require.NoError(t, f.store.InTx(t.Context(), func(tx ports.Store) error {
		incomplete, err = f.Merge(t.Context(), tx, alerts.File{Channels: []domain.AlertChannel{saved}}, nil)

		return err
	}))
	assert.Equal(t, []string{"Siren"}, incomplete)
}
