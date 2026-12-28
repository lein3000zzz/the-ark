package cliproxy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/embedtest"
)

const (
	modelsPath    = "/v8/management/credentials/models"
	oldModelsPath = "/v0/management/auth-files/models"
	excludedPath  = "/v0/management/oauth-excluded-models"
	pluginsPath   = "/v8/management/plugins"
	latestPath    = "/v8/management/server/latest-version"
)

func served(ids ...string) answer {
	entries := make([]string, len(ids))
	for i, id := range ids {
		entries[i] = fmt.Sprintf(`{"id":%q,"display_name":"The %s","owned_by":"acme labs"}`, id, id)
	}

	return answer{200, `{"models":[` + strings.Join(entries, ",") + `]}`}
}

func modelsByID(found payload) map[string]model {
	all := map[string]model{}
	for _, one := range found.Models {
		all[one.ID] = one
	}

	return all
}

func TestModels(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath: files(
			`{"auth_index":"a","id":"a.json","name":"a.json","provider":"acme","label":"A","status":"active","priority":5,"weight":"3",
			  "recent_requests":[`+buckets(7, 3)+`],"cooldowns":[
				{"scope":"model","model_key":"BIG-1","reason":"quota_exceeded","retry_at":"2026-01-15T12:30:00Z"}]}`,
			`{"auth_index":"b","id":"b.json","name":"b & c.json","provider":"acme","label":"B","status":"active"}`,
			`{"auth_index":"c","id":"c.json","name":"c.json","provider":"acme","label":"C","status":"error","unavailable":true,"cooldowns":[
				{"scope":"credential","reason":"credential_quota","retry_at":"2026-01-15T14:00:00Z"}]}`,
			`{"auth_index":"d","id":"d.json","name":"d.json","provider":"globex","label":"D","status":"active","excluded_models":["small-1","none-*"]}`,
			`{"auth_index":"e","id":"e.json","name":"e.json","provider":"globex","label":"E","status":"disabled","disabled":true}`,
			`{"auth_index":"f","id":"f.json","name":"f.json","provider":"globex","label":"F","status":"error","unavailable":true}`,
		),
		excludedPath:                       {200, `{"oauth-excluded-models":{"Acme":["*-preview","gone-1"]}}`},
		modelsPath + "?name=a.json":        served("big-1", "small-1", "new-preview"),
		modelsPath + "?name=b+%26+c.json":  served("Big-1"),
		modelsPath + "?name=c.json":        served("big-1"),
		modelsPath + "?name=d.json":        served("team/big-1", "other-preview"),
		modelsPath + "?name=f.json":        served("small-1"),
		oldModelsPath + "?name=never.json": served("never"),
	})
	driver, clock := newDriver()
	_, found := pollWith(t, driver, f)
	all := modelsByID(found)

	assert.Equal(t, []string{"big-1", "gone-1", "new-preview", "other-preview", "small-1", "team/big-1"}, func() []string {
		names := []string{}
		for _, one := range found.Models {
			names = append(names, one.ID)
		}

		return names
	}(), "in the order of their names")

	big := all["big-1"]
	assert.Equal(t, "acme labs", big.OwnedBy)
	assert.Equal(t, "The big-1", big.DisplayName)
	assert.Equal(t, []string{"acme"}, big.Providers)
	assert.Equal(t, []string{"a", "b", "c"}, big.Accounts)
	assert.Equal(t, 3, big.AccountsTotal)
	assert.Equal(t, 1, big.AvailableCount)
	require.Len(t, big.CoolingDown, 2)
	assert.Equal(t, "a", big.CoolingDown[0].AccountID)
	assert.Equal(t, "quota exceeded", big.CoolingDown[0].Reason)
	assert.Equal(t, 30, big.CoolingDown[0].RetryAt.Minute())
	assert.Equal(t, "c", big.CoolingDown[1].AccountID)
	assert.Equal(t, 14, big.CoolingDown[1].RetryAt.Hour())

	assert.Equal(t, []string{"a", "f"}, all["small-1"].Accounts)
	assert.Equal(t, 1, all["small-1"].AvailableCount, "one with an error takes no requests")
	assert.Equal(t, []string{"d"}, all["small-1"].ExcludedBy)
	assert.Equal(t, []string{"b", "c"}, all["new-preview"].ExcludedBy, "but not the one that serves it all the same")
	assert.Empty(t, all["other-preview"].ExcludedBy, "a pattern is about the models of its own provider")
	assert.Equal(t, []string{"a", "b", "c"}, all["gone-1"].ExcludedBy)
	assert.Zero(t, all["gone-1"].AccountsTotal)
	assert.Equal(t, []string{"acme"}, all["gone-1"].Providers)
	assert.Equal(t, 5, *found.Summary.ModelsTotal, "what nobody serves is not one of them")

	byID := map[string]*account{}
	for _, one := range found.Accounts {
		byID[one.ID] = one
	}

	assert.Equal(t, 3, *byID["a"].ModelsCount)
	assert.Nil(t, byID["e"].ModelsCount, "nobody asks about an account that is off")
	assert.Equal(t, []string{"*-preview", "gone-1"}, byID["a"].ExcludedModels)
	assert.Equal(t, []string{"small-1", "none-*"}, byID["d"].ExcludedModels)
	assert.Equal(t, int64(5), *byID["a"].Priority)
	assert.Equal(t, int64(3), *byID["a"].Weight)
	assert.Nil(t, byID["b"].Priority)
	assert.Equal(t, "b & c.json", byID["b"].FileName)
	assert.Equal(t, "a", byID["a"].AuthIndex)
	require.Len(t, byID["a"].Recent, 6)
	assert.Equal(t, bucket{Success: 7, Failed: 3}, byID["a"].Recent[5])

	assert.Equal(t, 5, f.count(modelsPath))

	*clock = clock.Add(modelsFresh - time.Second)
	_, _ = pollWith(t, driver, f)
	assert.Equal(t, 5, f.count(modelsPath))
	assert.Equal(t, 1, f.count(excludedPath))

	f.mu.Lock()
	f.answers[modelsPath+"?name=a.json"] = answer{503, `{"error":"core auth manager unavailable"}`}
	f.mu.Unlock()

	*clock = clock.Add(time.Second)
	_, found = pollWith(t, driver, f)
	assert.Equal(t, 10, f.count(modelsPath))
	assert.Contains(t, modelsByID(found), "new-preview", "what was known stays for a while")
	assert.Equal(t, []note{{Part: "models", Message: "no answer about 1 account: answered 503 core auth manager unavailable"}}, found.Notes)
}

func TestModelsOfOlderVersions(t *testing.T) {
	t.Parallel()

	entry := `{"auth_index":"%s","name":"%s.json","provider":"acme","label":"A","status":"active","cooldowns":[
		{"scope":"model","model_key":"slow-1","reason":"quota","retry_at":"2026-01-15T12:30:00Z"}]}`
	list := files(fmt.Sprintf(entry, "a", "a"), fmt.Sprintf(entry, "b", "b"))

	f := newFake(t, map[string]answer{filesPath: list, oldModelsPath: served("old-1")})
	_, found := poll(t, f)
	assert.Equal(t, 2, modelsByID(found)["old-1"].AccountsTotal)
	assert.NotContains(t, modelsByID(found), "slow-1", "the accounts do not serve it")

	f = newFake(t, map[string]answer{filesPath: list})
	driver, _ := newDriver()
	_, found = pollWith(t, driver, f)
	assert.Empty(t, found.Notes, "what a version does not have is no failure")
	assert.Nil(t, found.Summary.ModelsTotal)
	assert.Nil(t, found.Accounts[0].ModelsCount)
	assert.Equal(t, 1, f.count(modelsPath), "one try tells for all of them")
	require.Len(t, found.Models, 1)
	assert.Len(t, found.Models[0].CoolingDown, 2)
	assert.Zero(t, found.Models[0].AvailableCount)

	_, _ = pollWith(t, driver, f)
	assert.Equal(t, 1, f.count(modelsPath))
}

// The accounts of one file share its name, by which only the first of them would be found.
func TestAccountsOfOneFile(t *testing.T) {
	t.Parallel()

	_, found := poll(t, newFake(t, map[string]answer{
		filesPath: files(`{"auth_index":"a","id":"x.json","name":"x.json","provider":"acme","status":"active"}`,
			`{"auth_index":"b","id":"x.json::two","name":"x.json","provider":"acme","status":"active"}`),
		modelsPath + "?name=x.json":          served("one"),
		modelsPath + "?name=x.json%3A%3Atwo": served("two"),
	}))

	assert.Equal(t, []string{"a"}, modelsByID(found)["one"].Accounts)
	assert.Equal(t, []string{"b"}, modelsByID(found)["two"].Accounts)
}

func TestMatches(t *testing.T) {
	t.Parallel()

	for pattern, names := range map[string]string{
		"big-1": "big-1 BIG-1", "*": "a big-1", "big-*": "big-1 big-", "*-1": "big-1", "b*g*1": "big-1 bg1", "*ig*": "big-1",
	} {
		for name := range strings.FieldsSeq(names) {
			assert.True(t, matches(pattern, name), "%s %s", pattern, name)
		}
	}

	for pattern, name := range map[string]string{"big": "big-1", "big-*": "my-big-1", "*-2": "big-1", "a*a": "a", "b*x*1": "big-1"} {
		assert.False(t, matches(pattern, name), "%s %s", pattern, name)
	}
}

func TestSnapshotsStayWithinTheirSize(t *testing.T) {
	t.Parallel()

	var (
		entries []string
		names   []string
	)

	for i := range 400 {
		names = append(names, fmt.Sprintf("a-model-with-a-rather-long-name-%03d", i))
	}

	for i := range 100 {
		entries = append(entries, fmt.Sprintf(`{"auth_index":"%016d","name":"%d.json","provider":"acme","status":"active"}`, i, i))
	}

	f := newFake(t, map[string]answer{filesPath: files(entries...), modelsPath: served(names...)})
	driver, _ := newDriver()

	var (
		result struct{ Payload json.RawMessage }
		found  payload
	)

	for range 4 {
		polled, read := pollWith(t, driver, f)
		result.Payload, found = polled.Payload, read
	}

	assert.Less(t, len(result.Payload), maxSnapshot)
	assert.Len(t, found.Accounts, 100)
	assert.NotEmpty(t, found.Models)
	assert.Equal(t, 400, *found.Summary.ModelsTotal)
	assert.Equal(t, 100, found.Models[0].AccountsTotal)
	assert.Len(t, found.Models[0].Accounts, maxModelAccounts)
}

func TestPluginsVersionAndSwitches(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath: files(),
		pluginsPath: {200, `{"plugins_enabled":true,"plugins_dir":"/srv/secret-place","plugins":[
			{"id":"quota-one","path":"/srv/secret-place/quota-one.so","enabled":true,"effective_enabled":true,"priority":10,"supports_oauth":true,
			 "supports_quota":true,"quota_provider":"acme","metadata":{"name":"Quota One","version":"1.2.0","author":"x"}},
			{"id":"idle","enabled":false,"effective_enabled":false,"supports_quota":false,"metadata":null}]}`},
		latestPath:  {200, `{"latest-version":"v8.1.40"}`},
		settingPath: {200, `{"usage-statistics-enabled":true}`},
		"/v0/management/quota-exceeded/switch-project":       {200, `{"switch-project":false}`},
		"/v0/management/quota-exceeded/switch-preview-model": {200, `{"switch-preview-model":"hunter2"}`},
		"/v0/management/request-log":                         {500, `{}`},
		"/v0/management/logging-to-file":                     {200, `{"logging-to-file":true,"api-keys":["hunter2"]}`},
	})
	driver, clock := newDriver()
	result, found := pollWith(t, driver, f)

	ten := int64(10)
	assert.Equal(t, []plugin{
		{
			ID: "quota-one", Name: "Quota One", Version: "1.2.0", Enabled: true, EffectiveEnabled: true, Priority: &ten,
			SupportsOAuth: true, SupportsQuota: true, QuotaProvider: "acme",
		},
		{ID: "idle", Name: "idle"},
	}, found.Plugins)
	assert.NotContains(t, string(result.Payload), "secret-place")

	assert.Equal(t, "8.1.39", found.Summary.Version)
	assert.Equal(t, "8.1.40", found.Summary.LatestVersion)
	assert.True(t, found.Summary.UpdateAvailable)

	on, off := true, false
	assert.Equal(t, map[domain.ProxySwitch]*bool{
		domain.ProxySwitchProject: &off, domain.ProxySwitchPreviewModel: nil, domain.ProxyDebug: nil, domain.ProxyRequestLog: nil,
		domain.ProxyLoggingToFile: &on, domain.ProxyUsageStatistics: &on,
	}, found.Switches)
	assert.False(t, found.Capabilities.AllowManagementActions)
	assert.Empty(t, found.Notes)

	*clock = clock.Add(latestFresh - time.Second)
	_, _ = pollWith(t, driver, f)
	assert.Equal(t, 1, f.count(latestPath), "the proxy asks someone else each time")

	f.mu.Lock()
	f.answers[latestPath] = answer{502, `{"error":"request_failed"}`}
	f.mu.Unlock()

	*clock = clock.Add(time.Second)
	_, found = pollWith(t, driver, f)
	assert.Equal(t, 2, f.count(latestPath))
	assert.Equal(t, "8.1.40", found.Summary.LatestVersion, "it does not become unknown again")
	assert.Empty(t, found.Notes, "nothing depends on it")

	config := json.RawMessage(fmt.Sprintf(`{"base_url":%q,"allow_management_actions":true}`, f.url))
	allowed, err := driver.Poll(t.Context(), config, json.RawMessage(keySecret))
	require.NoError(t, err)
	assert.Contains(t, string(allowed.Payload), `"capabilities":{"allow_management_actions":true}`)
}

func TestTheWholeOfAQuota(t *testing.T) {
	t.Parallel()

	entry := func(index string) string {
		return fmt.Sprintf(`{"auth_index":%q,"provider":"acme","label":%q,"status":"active","supports_quota":true}`, index, index)
	}

	f := newFake(t, map[string]answer{filesPath: files(entry("a"), entry("b"), entry("c"))})
	f.quotas = map[string]answer{
		"a": {200, `{"subscription":{"plan":"gold","tierName":"Tier 3","tierId":"t-3"},"serverTimeOffsetMs":600000,
			"summary":[
				{"key":"balance","label":"Balance","value":12.5,"format":"currency","currency":"eur"},
				{"key":"credits","label":"Credits","value":0,"unit":"credits","format":"number"},
				{"key":"odd","label":"Odd","value":3,"format":"currency","currency":"coins"},
				{"key":"text","label":"Text","value":"12"},{"label":"","value":1},"nonsense"],
			"groups":[{"displayName":"Chat","buckets":[
				{"window":"5h","description":"Rolling window","remainingFraction":0.5,"resetTime":"2026-01-15T12:05:00Z"},
				{"window":"7d","description":"Weekly","remainingFraction":0.25,"resetTime":"2026-01-15T13:00:00Z"},
				{"description":"Images","remainingFraction":1}]}]}`},
		"b": {200, `{"subscription":{"tier_name":"Tier 1","tier_id":7},"server_time_offset_ms":-1000,"summary":{"no":"list"},
			"groups":[{"buckets":[{"window":"5h","remaining_fraction":0.75,"reset_time":"2026-01-15T13:00:00Z"}]}]}`},
		"c": {200, `{"serverTimeOffsetMs":864000000000,"groups":[{"buckets":[{"window":"5h","remainingFraction":0.75}]}]}`},
	}

	_, found := poll(t, f)
	a, b := found.Accounts[0], found.Accounts[1]

	assert.Equal(t, []string{"gold", "Tier 3", "t-3"}, []string{a.Plan, a.Tier, a.TierID})
	assert.Equal(t, []string{"Tier 1", "Tier 1", "7"}, []string{b.Plan, b.Tier, b.TierID})
	assert.Equal(t, []quotaMetric{
		{Key: "balance", Label: "Balance", Value: 12.5, Format: "currency", Currency: "EUR"},
		{Key: "credits", Label: "Credits", Unit: "credits", Format: "number"},
		{Key: "odd", Label: "Odd", Value: 3, Format: "number"},
	}, a.QuotaSummary)
	assert.Empty(t, b.QuotaSummary)
	assert.Equal(t, now, *a.QuotaObservedAt)

	require.Len(t, found.Quotas, 5)

	five, week, images := found.Quotas[0], found.Quotas[1], found.Quotas[2]
	assert.Equal(t, "Rolling window", five.Description)
	assert.True(t, five.Renewed, "where the provider is, it is ten minutes later")
	assert.InDelta(t, 100, five.RemainingPct, 0)
	assert.Equal(t, "Weekly", week.Description)
	assert.Equal(t, "7d", week.Window)
	assert.InDelta(t, 600000, week.ServerTimeOffsetMS, 0)
	assert.Equal(t, 13, week.ResetsAt.Hour(), "as the provider has it")
	assert.Equal(t, "Images", images.Window)
	assert.Empty(t, images.Description, "it is not said twice")
	assert.InDelta(t, -1000, found.Quotas[3].ServerTimeOffsetMS, 0)
	assert.Zero(t, found.Quotas[4].ServerTimeOffsetMS, "no clock is wrong by years")
}

func TestQuotasOfPlugins(t *testing.T) {
	t.Parallel()

	installed := func(id, provider string, on bool) string {
		return fmt.Sprintf(`{"id":%q,"enabled":true,"effective_enabled":%t,"supports_quota":true,"quota_provider":%q}`, id, on, provider)
	}
	list := answer{200, `{"plugins":[` + strings.Join([]string{
		installed("one", "Acme", true), installed("two", "acme", true), installed("off", "acme", false),
		installed("else", "globex", true), installed("../../config", "acme", true),
	}, ",") + `]}`}
	entries := files(
		`{"auth_index":"a","provider":"acme","label":"A","status":"active","supports_quota":true}`,
		`{"auth_index":"z","provider":"other","label":"Z","status":"active","supports_quota":true}`,
	)
	windowOf := func(name string) answer {
		return answer{200, fmt.Sprintf(`{"summary":[{"key":"n","label":%q,"value":1}],"groups":[{"buckets":[{"window":%q,"remainingFraction":0.5}]}]}`, name, name)}
	}

	f := newFake(t, map[string]answer{filesPath: entries, pluginsPath: list})
	f.quotas = map[string]answer{"a one": windowOf("w1"), "a two": windowOf("w2"), "z": windowOf("w3")}
	_, found := poll(t, f)

	require.Len(t, found.Quotas, 3)
	assert.Equal(t, []string{"one w1", "two w2", " w3"}, []string{
		found.Quotas[0].Plugin + " " + found.Quotas[0].Window, found.Quotas[1].Plugin + " " + found.Quotas[1].Window,
		found.Quotas[2].Plugin + " " + found.Quotas[2].Window,
	})
	assert.Len(t, found.Accounts[0].QuotaSummary, 2)
	assert.Equal(t, "two", found.Accounts[0].QuotaSummary[1].Plugin)
	assert.Equal(t, 3, f.count(quotaPath))

	// Without the older address, each plugin has one of its own.
	f = newFake(t, map[string]answer{
		filesPath: entries, pluginsPath: list,
		pluginsPath + "/one/quota?auth_index=a": windowOf("w1"), pluginsPath + "/two/quota?auth_index=a": {404, `{"error":"quota provider not found for plugin"}`},
	})
	_, found = poll(t, f)
	require.Len(t, found.Quotas, 1)
	assert.Equal(t, "one", found.Quotas[0].Plugin)
	assert.Empty(t, found.Notes)
}

func TestModelsCanBeFound(t *testing.T) {
	t.Parallel()

	result, _ := poll(t, newFake(t, map[string]answer{
		filesPath:    files(`{"auth_index":"a","name":"a.json","provider":"acme","label":"A","status":"active"}`),
		modelsPath:   served("vendor/big 1"),
		excludedPath: {200, `{"oauth-excluded-models":{"acme":["gone-1"]}}`},
		usagePath:    {200, `{"usage":{"total_requests":2,"apis":{"unknown":{"models":{"Vendor/Big 1":{"total_requests":1},"past-1":{"total_requests":1}}}}}}`},
	}))
	connector := domain.Connector{ID: uuid.New(), Name: "Home"}
	page := "/cliproxy?connector=" + connector.ID.String()
	items := slices.DeleteFunc(New(nil).SearchItems(result.Payload, connector), func(item domain.SearchItem) bool { return item.Kind != "model" })

	assert.Equal(t, []domain.SearchItem{
		{
			Kind: "model", Title: "gone-1", Subtitle: "excluded · Home", URL: page + "&tab=models&q=gone-1",
			Keywords: []string{"cliproxy", "", "", "acme"},
		},
		{
			Kind: "model", Title: "vendor/big 1", Subtitle: "1 of 1 account available · Home", URL: page + "&tab=models&q=vendor%2Fbig+1",
			Keywords: []string{"cliproxy", "The vendor/big 1", "acme labs", "acme"},
		},
		{Kind: "model", Title: "past-1", Subtitle: "1 request · Home", URL: page + "&model=past-1", Keywords: []string{"cliproxy"}},
	}, items)
}

// A public page has the numbers it always had, whatever else is read.
func TestStrangersSeeNothingNew(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath: files(`{"id":"one.json","name":"private-file.json","auth_index":"idx1","provider":"alpha","label":"ada","status":"active",
			"supports_quota":true,"priority":77}`),
		modelsPath:   served("private-model"),
		excludedPath: {200, `{"oauth-excluded-models":{"alpha":["private-pattern"]}}`},
		pluginsPath:  {200, `{"plugins":[{"id":"private-plugin","effective_enabled":true,"supports_quota":true,"quota_provider":"alpha"}]}`},
		latestPath:   {200, `{"latest-version":"v9.9.9"}`},
		settingPath:  {200, `{"usage-statistics-enabled":true}`},
	})
	f.quotas["idx1 private-plugin"] = answer{200, `{"subscription":{"plan":"private-plan","tierId":"private-tier"},
		"summary":[{"key":"balance","label":"private-balance","value":4321.5}],
		"groups":[{"displayName":"private-group","buckets":[{"window":"5h","description":"private-words","remainingFraction":0.84}]}]}`}

	result, found := poll(t, f)
	require.Len(t, found.Accounts[0].QuotaSummary, 1)
	require.Len(t, found.Models, 2)

	view, raw := embedtest.Show(t, domain.EmbedCLIProxy, domain.EmbedConfig{}, f.config(), result)
	assert.InDelta(t, 84, *view.CLIProxy.QuotaRemainingPct, 0.1)

	for _, private := range []string{
		"private", "ada", "idx1", "4321.5", "priority", "9.9.9", "8.1.39", "models", "plugins", "switches", "capabilities", "usage_statistics",
	} {
		assert.NotContains(t, raw, private)
	}
}
