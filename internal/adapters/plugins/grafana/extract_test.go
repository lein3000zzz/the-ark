package grafana

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestExtractSignals(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	signals := driver.ExtractSignals(json.RawMessage(`{
		"summary":{"alerts_firing":3,"alerts_pending":1},
		"alerts":[{"name":"a","state":"firing","silenced":true},{"name":"b","state":"firing"},{"name":"c","state":"pending","silenced":true}],
		"queries":[
			{"id":"cpu","title":"CPU","unit":"%","value":34.4},{"id":"none","title":"None","value":null},
			{"id":"zero","title":"Zero","value":0}]}`), domain.Connector{})

	assert.Equal(t, []domain.Signal{
		{Key: "alerts.firing", Label: "Alerts firing", Kind: domain.SignalNumeric, Value: 3},
		{Key: "alerts.silenced", Label: "Alerts silenced", Kind: domain.SignalNumeric, Value: 2},
		{Key: "query.cpu", Label: "CPU", Unit: "%", Kind: domain.SignalNumeric, Value: 34.4},
		{Key: "query.zero", Label: "Zero", Kind: domain.SignalNumeric},
	}, signals)

	for _, signal := range signals {
		assert.True(t, signal.Valid(), signal.Key)
	}

	// That nobody may read the alerts does not mean that none fires.
	assert.Empty(t, driver.ExtractSignals(json.RawMessage(`{"summary":{"alerts_firing":null},"alerts":[]}`), domain.Connector{}))

	for _, odd := range []string{`{}`, `null`, `[]`, `{"queries":7}`, ``} {
		assert.Empty(t, driver.ExtractSignals(json.RawMessage(odd), domain.Connector{}), odd)
	}
}
