package tailscale

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// onlineWithin is how recently a device was seen to count as online, for a control server that
// does not say whether it is connected.
const onlineWithin = 3 * time.Minute

// apiDevice is a device as the API describes it.
type apiDevice struct {
	ID                 string    `json:"id"`
	NodeID             string    `json:"nodeId"`
	Name               string    `json:"name"`
	Hostname           string    `json:"hostname"`
	User               string    `json:"user"`
	OS                 string    `json:"os"`
	ClientVersion      string    `json:"clientVersion"`
	UpdateAvailable    bool      `json:"updateAvailable"`
	Addresses          []string  `json:"addresses"`
	ConnectedToControl *bool     `json:"connectedToControl"`
	LastSeen           rest.Time `json:"lastSeen"`
	Tags               []string  `json:"tags"`
	Authorized         bool      `json:"authorized"`
	AdvertisedRoutes   []string  `json:"advertisedRoutes"`
	EnabledRoutes      []string  `json:"enabledRoutes"`
	KeyExpiryDisabled  bool      `json:"keyExpiryDisabled"`
	Expires            rest.Time `json:"expires"`
}

// payload is a snapshot of a tailnet. Its fields are what the pages read.
type payload struct {
	Summary summary  `json:"summary"`
	Devices []device `json:"devices"`
	// ExpiryWarnDays is how early a key counts as expiring soon.
	ExpiryWarnDays int `json:"expiry_warn_days"`
}

type summary struct {
	DevicesTotal      int `json:"devices_total"`
	DevicesOnline     int `json:"devices_online"`
	DevicesOffline    int `json:"devices_offline"`
	ExitNodesTotal    int `json:"exit_nodes_total"`
	ExitNodesOnline   int `json:"exit_nodes_online"`
	KeysExpired       int `json:"keys_expired"`
	KeysExpiringSoon  int `json:"keys_expiring_soon"`
	UnauthorizedCount int `json:"unauthorized_count"`
	UpdatesAvailable  int `json:"updates_available"`
}

type device struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Hostname          string     `json:"hostname"`
	User              string     `json:"user"`
	OS                string     `json:"os"`
	ClientVersion     string     `json:"client_version"`
	UpdateAvailable   bool       `json:"update_available"`
	Addresses         []string   `json:"addresses"`
	Online            bool       `json:"online"`
	LastSeen          *time.Time `json:"last_seen"`
	Tags              []string   `json:"tags"`
	Authorized        bool       `json:"authorized"`
	IsExitNode        bool       `json:"is_exit_node"`
	ExitNodeEnabled   bool       `json:"exit_node_enabled"`
	KeyExpiryDisabled bool       `json:"key_expiry_disabled"`
	Expires           *time.Time `json:"expires"`
	KeyExpired        bool       `json:"key_expired"`
	KeyExpiringSoon   bool       `json:"key_expiring_soon"`
}

// Poll lists the devices.
func (d *Driver) Poll(ctx context.Context, rawConfig, rawSecret json.RawMessage) (ports.PollResult, error) {
	cfg, given, err := open(rawConfig, rawSecret)
	if err != nil {
		return ports.PollResult{}, err
	}

	listed, latency, err := d.devices(ctx, cfg, given)
	if err != nil {
		return ports.PollResult{}, err
	}

	now := d.now()
	found := payload{Devices: make([]device, 0, len(listed)), ExpiryWarnDays: cfg.warnDays()}

	for _, raw := range listed {
		found.Devices = append(found.Devices, describe(raw, now, cfg.warnDays()))
	}

	slices.SortStableFunc(found.Devices, func(a, b device) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Hostname), strings.ToLower(b.Hostname)), cmp.Compare(a.Name, b.Name))
	})

	found.Summary = summarize(found.Devices)

	raw, err := json.Marshal(found)
	if err != nil {
		return ports.PollResult{}, fmt.Errorf("encode snapshot: %w", err)
	}

	status, reason := assess(found)

	return ports.PollResult{
		Status: status, Reason: reason, LatencyMS: latency, Payload: raw,
		Samples: []domain.MetricSample{
			{Key: "devices_total", Value: float64(found.Summary.DevicesTotal)},
			{Key: "devices_online", Value: float64(found.Summary.DevicesOnline)},
			{Key: "keys_expiring", Value: float64(found.Summary.KeysExpiringSoon)},
			{Key: "exit_nodes_online", Value: float64(found.Summary.ExitNodesOnline)},
		},
	}, nil
}

func describe(raw apiDevice, now time.Time, warnDays int) device {
	approved := slices.ContainsFunc(raw.EnabledRoutes, isDefaultRoute)
	offered := slices.ContainsFunc(raw.AdvertisedRoutes, isDefaultRoute)
	name := strings.TrimSuffix(raw.Name, ".")
	first, _, _ := strings.Cut(name, ".")

	described := device{
		ID:              cmp.Or(raw.ID, raw.NodeID),
		Name:            name,
		Hostname:        cmp.Or(raw.Hostname, first),
		User:            raw.User,
		OS:              raw.OS,
		ClientVersion:   raw.ClientVersion,
		UpdateAvailable: raw.UpdateAvailable,
		Addresses:       append([]string{}, raw.Addresses...),
		Online:          isOnline(raw, now),
		LastSeen:        raw.LastSeen.Time,
		Tags:            append([]string{}, raw.Tags...),
		Authorized:      raw.Authorized,
		IsExitNode:      approved || offered,
		// It takes both: an approval outlasts the offer.
		ExitNodeEnabled:   approved && offered,
		KeyExpiryDisabled: raw.KeyExpiryDisabled,
		Expires:           raw.Expires.Time,
	}

	if expires := raw.Expires.Time; expires != nil && !raw.KeyExpiryDisabled {
		described.KeyExpired = !expires.After(now)
		described.KeyExpiringSoon = !described.KeyExpired && !expires.After(now.AddDate(0, 0, warnDays))
	}

	return described
}

func isOnline(raw apiDevice, now time.Time) bool {
	if raw.ConnectedToControl != nil {
		return *raw.ConnectedToControl
	}

	return raw.LastSeen.Time != nil && now.Sub(*raw.LastSeen.Time) <= onlineWithin
}

// isDefaultRoute says whether a route is that of an exit node, which leads everywhere.
func isDefaultRoute(route string) bool { return route == "0.0.0.0/0" || route == "::/0" }

func summarize(devices []device) summary {
	sum := summary{DevicesTotal: len(devices)}
	tally := func(applies bool, counter *int) {
		if applies {
			*counter++
		}
	}

	for _, device := range devices {
		tally(device.Online, &sum.DevicesOnline)
		tally(!device.Online, &sum.DevicesOffline)
		tally(device.IsExitNode, &sum.ExitNodesTotal)
		tally(device.ExitNodeEnabled && device.Online, &sum.ExitNodesOnline)
		tally(device.KeyExpired, &sum.KeysExpired)
		tally(device.KeyExpiringSoon, &sum.KeysExpiringSoon)
		tally(!device.Authorized, &sum.UnauthorizedCount)
		tally(device.UpdateAvailable, &sum.UpdatesAvailable)
	}

	return sum
}

// assess calls a tailnet degraded when someone has to do something about a device. That one is
// offline is nothing unusual.
func assess(found payload) (domain.Status, string) {
	var problems []string

	add := func(number int, text string) {
		if number > 0 {
			problems = append(problems, text)
		}
	}

	sum := found.Summary
	add(sum.KeysExpired, rest.Count(sum.KeysExpired, "key")+" expired")
	add(sum.KeysExpiringSoon, fmt.Sprintf("%s about to expire within %s",
		rest.Count(sum.KeysExpiringSoon, "key"), rest.Count(found.ExpiryWarnDays, "day")))
	add(sum.UnauthorizedCount, rest.Count(sum.UnauthorizedCount, "device")+" waiting for approval")

	if len(problems) == 0 {
		return domain.StatusOK, ""
	}

	return domain.StatusDegraded, strings.Join(problems, ", ")
}

// SearchItems lists the devices.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	items := make([]domain.SearchItem, 0, len(known.Devices))

	for _, device := range known.Devices {
		state := "offline"
		if device.Online {
			state = "online"
		}

		items = append(items, domain.SearchItem{
			Kind:     "device",
			Title:    cmp.Or(device.Hostname, device.Name, device.ID),
			Subtitle: fmt.Sprintf("%s, %s · %s", cmp.Or(device.Name, "Device"), state, connector.Name),
			URL:      "/tailscale?connector=" + connector.ID.String() + "&device=" + url.QueryEscape(device.ID),
			Keywords: slices.Concat([]string{"tailscale", device.OS, device.User}, device.Addresses, device.Tags),
		})
	}

	return items
}
