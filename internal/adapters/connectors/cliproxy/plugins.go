package cliproxy

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/semver"
)

const (
	maxPlugins = 100

	// The proxy asks for its newest release each time it is asked itself.
	latestFresh = time.Hour
	// latestRetry is when to ask again after there was no answer.
	latestRetry   = 10 * time.Minute
	latestTimeout = 5 * time.Second
)

// apiPlugin is a plugin of the proxy. The answer has more, such as where it is on the disk.
type apiPlugin struct {
	ID               string `json:"id"`
	Enabled          bool   `json:"enabled"`
	EffectiveEnabled bool   `json:"effective_enabled"`
	Priority         number `json:"priority"`
	SupportsOAuth    bool   `json:"supports_oauth"`
	SupportsQuota    bool   `json:"supports_quota"`
	QuotaProvider    string `json:"quota_provider"`
	Metadata         *struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"metadata"`
}

// fetchPlugins returns the plugins, or nil if this version has none.
func (s *session) fetchPlugins(ctx context.Context) (*apiPlugins, error) {
	return optional[apiPlugins](ctx, s, newManagementPath+"/plugins", managementPath+"/plugins")
}

type apiPlugins struct {
	Plugins []apiPlugin `json:"plugins"`
}

// list returns the plugins, or none if this version has no such thing.
func (p *apiPlugins) list() []apiPlugin {
	if p == nil {
		return nil
	}

	return p.Plugins
}

func (s *session) readPlugins(plugins []apiPlugin) []plugin {
	found := []plugin{}

	for _, one := range plugins[:min(len(plugins), maxPlugins)] {
		read := plugin{
			ID: s.hider.name(one.ID), Enabled: one.Enabled, EffectiveEnabled: one.EffectiveEnabled, Priority: one.Priority.value,
			SupportsOAuth: one.SupportsOAuth, SupportsQuota: one.SupportsQuota, QuotaProvider: s.hider.clean(one.QuotaProvider),
		}

		if one.Metadata != nil {
			read.Name, read.Version = s.hider.clean(one.Metadata.Name), s.hider.clean(one.Metadata.Version)
		}

		read.Name = cmp.Or(read.Name, read.ID)
		found = append(found, read)
	}

	return found
}

// place is where a setting is. The older address has an object with the setting in it, by the name
// that the address ends with, and takes one with a value. The newer one has the value itself.
type place struct{ older, newer string }

var switchPlaces = map[domain.ProxySwitch]place{
	domain.ProxySwitchProject: {
		managementPath + "/quota-exceeded/switch-project", newManagementPath + "/config/quota-exceeded/switch-project",
	},
	domain.ProxySwitchPreviewModel: {
		managementPath + "/quota-exceeded/switch-preview-model", newManagementPath + "/config/quota-exceeded/switch-preview-model",
	},
	domain.ProxyDebug:         {managementPath + "/debug", newManagementPath + "/config/observability/logs/debug"},
	domain.ProxyRequestLog:    {managementPath + "/request-log", newManagementPath + "/config/observability/logs/request-log"},
	domain.ProxyLoggingToFile: {managementPath + "/logging-to-file", newManagementPath + "/config/observability/logs/logging-to-file"},
	domain.ProxyUsageStatistics: {
		managementPath + "/usage-statistics-enabled", newManagementPath + "/config/observability/usage/usage-statistics-enabled",
	},
}

// fetchSwitch reads a setting, or returns nil if it cannot be read.
func (s *session) fetchSwitch(ctx context.Context, name domain.ProxySwitch) *bool {
	var (
		where  = switchPlaces[name]
		answer map[string]any
		on, ok bool
	)

	err := s.get(ctx, where.older, &answer)
	if err == nil {
		on, ok = answer[path.Base(where.older)].(bool)
	} else if noRoute(err) {
		var value any

		err = s.get(ctx, where.newer, &value)
		on, ok = value.(bool)
		// What is not in the config is off.
		ok = ok || (rest.IsStatus(err, http.StatusNotFound) && !noRoute(err))
	}

	if !ok {
		return nil
	}

	return &on
}

func (s *session) putSwitch(ctx context.Context, name domain.ProxySwitch, on bool) error {
	where := switchPlaces[name]

	err := s.either(ctx, http.MethodPut, where.older, "", map[string]bool{"value": on}, nil)
	if errors.Is(err, errTooOld) {
		err = s.either(ctx, http.MethodPut, where.newer, "", on, nil)
	}

	return err
}

// fetchSwitches reads the settings one by one, as the answer that has all of them has every key in
// it as well. What cannot be read is nil.
func (s *session) fetchSwitches(ctx context.Context) map[domain.ProxySwitch]*bool {
	var (
		mu    sync.Mutex
		found = make(map[domain.ProxySwitch]*bool, len(switchPlaces))
	)

	inParallel(ctx, len(switchPlaces), domain.ProxySwitches(), func(name domain.ProxySwitch) {
		on := s.fetchSwitch(ctx, name)

		mu.Lock()
		defer mu.Unlock()

		found[name] = on
	})

	for _, name := range domain.ProxySwitches() {
		if _, ok := found[name]; !ok {
			found[name] = nil
		}
	}

	return found
}

type knownVersion struct {
	next    time.Time
	version string
}

// versionCache keeps the newest release that each proxy knows of, in memory alone.
type versionCache struct {
	mu    sync.Mutex
	known map[refusalKey]knownVersion
}

func newVersionCache() *versionCache { return &versionCache{known: map[refusalKey]knownVersion{}} }

func (c *versionCache) get(proxy refusalKey) knownVersion {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.known[proxy]
}

func (c *versionCache) put(proxy refusalKey, now time.Time, given knownVersion) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for other, known := range c.known {
		if now.Sub(known.next) >= latestFresh {
			delete(c.known, other)
		}
	}

	c.known[proxy] = given
}

// fetchLatest returns the newest release, or nothing when the proxy cannot tell. It has to reach
// the internet for that, and nothing depends on it.
func (d *Driver) fetchLatest(ctx context.Context, s *session) string {
	proxy := keyOf(s)

	known := d.latest.get(proxy)
	if s.now.Before(known.next) {
		return known.version
	}

	ctx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()

	var answer struct {
		Version string `json:"latest-version"`
	}

	known.next = s.now.Add(latestRetry)

	err := s.either(ctx, http.MethodGet, newManagementPath+"/server/latest-version", managementPath+"/latest-version", nil, &answer)
	if err == nil && answer.Version != "" {
		known = knownVersion{next: s.now.Add(latestFresh), version: strings.TrimPrefix(s.hider.clean(answer.Version), "v")}
	}

	d.latest.put(proxy, s.now, known)

	return known.version
}

// setVersions compares what runs with what there is.
func (s *summary) setVersions(version, latest string) {
	s.Version, s.LatestVersion, s.UpdateAvailable = version, latest, semver.Newer(latest, version)
}
