package cliproxy

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestExtractSignals(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	signals := driver.ExtractSignals(json.RawMessage(`{
		"summary":{"in_flight":0,"accounts_healthy":4,"accounts_total":5,"recent_error_rate_pct":12.5,"lowest_quotas":[
			{"provider":"alpha","remaining_pct":40},{"provider":"beta","remaining_pct":5}]},
		"quotas":[
			{"account_id":"a1","account":"Ada","provider":"alpha","window":"5h","remaining_pct":90},
			{"account_id":"a1","account":"Ada","provider":"alpha","window":"7d","remaining_pct":40},
			{"account_id":"a2","account":"","provider":"beta","window":"5h","remaining_pct":5},
			{"account_id":"a3","account":"Off","provider":"beta","window":"5h","remaining_pct":1,"disabled":true}]}`), domain.Connector{})

	quota := func(entity, label string, left float64) domain.Signal {
		return domain.Signal{
			Key: "quota.remaining_pct", Entity: entity, EntityLabel: label, Label: "Quota left", Unit: "%", Kind: domain.SignalNumeric, Value: left,
		}
	}

	assert.Equal(t, []domain.Signal{
		{Key: "requests.in_flight", Label: "Requests in flight", Kind: domain.SignalNumeric},
		{Key: "accounts.active", Label: "Active accounts", Kind: domain.SignalNumeric, Value: 4},
		{Key: "error_rate.recent_pct", Label: "Requests that failed in the last hour", Unit: "%", Kind: domain.SignalNumeric, Value: 12.5},
		quota("provider/alpha", "alpha", 40), quota("provider/beta", "beta", 5),
		quota("account/a1", "Ada", 40), quota("account/a2", "a2", 5),
	}, signals)

	for _, signal := range signals {
		assert.True(t, signal.Valid(), signal.Key)
	}

	for _, odd := range []string{`{}`, `null`, `[]`, `{"quotas":7}`, ``} {
		assert.Empty(t, driver.ExtractSignals(json.RawMessage(odd), domain.Connector{}), odd)
	}
}

func TestDescribeAction(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	describe := func(params string) (domain.PluginActionDescription, error) {
		return driver.DescribeAction(domain.PluginActionRequest{Action: ActionManage, Params: json.RawMessage(params)})
	}

	about, err := describe(`{"action":"set_switch","key":"debug","value":false}`)
	require.NoError(t, err)
	assert.Equal(t, "cliproxy.action.set_switch", about.AuditAction)
	assert.Equal(t, map[string]any{"key": "debug", "value": false}, about.Details)
	assert.False(t, about.Harmless)

	about, err = describe(`{"action":"refresh_quota"}`)
	require.NoError(t, err)
	assert.True(t, about.Harmless, "it only reads")

	for _, odd := range []string{`{}`, `[]`, `{"action":"reset_quota"}`, `{"action":"refresh_models","force":true}`} {
		var invalid *domain.InvalidError

		_, err := describe(odd)
		require.ErrorAs(t, err, &invalid, odd)
	}
}

func TestQueriesThatMakeNoSense(t *testing.T) {
	t.Parallel()

	for query, params := range map[string][]string{
		"logs": {`[]`, `{"limit":0}`, `{"limit":1001}`, `{"cursor":"a&b"}`, `{"path":"/etc"}`}, "error_logs": {`{"name":"x"}`},
		"error_log": {`{}`, `{"name":"../config.yaml"}`, `{"name":"error-a..b.log"}`}, "config": {`{}`},
	} {
		for _, one := range params {
			var invalid *domain.InvalidError

			_, err := New(nil).ExecuteQuery(t.Context(), domain.PluginQueryRequest{Query: query, Params: json.RawMessage(one)})
			require.ErrorAs(t, err, &invalid, "%s %s", query, one)
		}
	}
}
