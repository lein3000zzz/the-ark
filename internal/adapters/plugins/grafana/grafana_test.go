package grafana

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/embedtest"
)

const (
	token       = "glsa_hunter2"
	tokenSecret = `{"service_account_token":"glsa_hunter2"}`

	healthy = `{"database":"ok","version":"12.1.0","commit":"abc"}`
	noRules = `{"status":"success","data":{"groups":[]}}`
)

var now = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

type answer struct {
	status int
	body   string
}

// fake is a Grafana that answers by path. What a test does not name is empty, and queries are
// answered by their expression.
type fake struct {
	url string

	mu      sync.Mutex
	answers map[string]answer
	queries map[string]answer
	// asked are the requests with a right token.
	asked []*url.URL
	sent  []map[string]any
}

func newFake(t *testing.T, answers map[string]answer) *fake {
	t.Helper()

	f := &fake{answers: map[string]answer{
		"/api/health":                          {200, healthy},
		"/api/org":                             {200, `{"id":1,"name":"Main Org."}`},
		"/api/prometheus/grafana/api/v1/rules": {200, noRules},
		"/api/search":                          {200, `[]`},
		"/api/datasources":                     {200, `[]`},
		"/api/alertmanager/grafana/api/v2/alerts": {500, `{}`},
	}, queries: map[string]answer{}}

	for path, given := range answers {
		f.answers[path] = given
	}

	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	f.url = server.URL

	return f
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/api/health" {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusTeapot)

			return
		}
	} else if r.Header.Get("Authorization") != "Bearer "+token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Invalid API key glsa_hunter2-wrong"}`))

		return
	}

	f.asked = append(f.asked, r.URL)
	given, ok := f.answers[r.URL.Path]

	if r.URL.Path == "/api/ds/query" && r.Method == http.MethodPost {
		var body struct {
			Queries []map[string]any `json:"queries"`
		}

		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &body) != nil || len(body.Queries) != 1 || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusTeapot)

			return
		}

		f.sent = append(f.sent, body.Queries[0])
		expr, _ := body.Queries[0]["expr"].(string)
		given, ok = f.queries[expr]
	}

	if !ok {
		given = answer{404, `{"message":"Not found"}`}
	}

	w.WriteHeader(given.status)
	_, _ = w.Write([]byte(given.body))
}

func (f *fake) config(more string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"base_url":%q%s}`, f.url, more))
}

func (f *fake) requested(path string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()

	var found []url.Values

	for _, asked := range f.asked {
		if asked.Path == path {
			found = append(found, asked.Query())
		}
	}

	return found
}

func newDriver() *Driver {
	driver := New(nil)
	driver.now = func() time.Time { return now }

	return driver
}

func poll(t *testing.T, f *fake, more string) (ports.PollResult, payload) {
	t.Helper()

	result, err := newDriver().Poll(t.Context(), f.config(more), json.RawMessage(tokenSecret))
	require.NoError(t, err)
	assert.NotContains(t, string(result.Payload), "hunter2")
	assert.NotContains(t, result.Reason, "hunter2")

	var found payload
	require.NoError(t, json.Unmarshal(result.Payload, &found))

	return result, found
}

func metrics(result ports.PollResult) map[string]float64 {
	values := map[string]float64{}
	for _, sample := range result.Samples {
		values[sample.Key] = sample.Value
	}

	return values
}

func queryConfig(id, expr string) string {
	return fmt.Sprintf(`{"id":%q,"title":"Card %s","datasource_uid":"prom","expr":%q,"unit":"%%"}`, id, id, expr)
}

func series(name string, minutesAgo []int, values string) string {
	times := make([]string, 0, len(minutesAgo))
	for _, ago := range minutesAgo {
		times = append(times, fmt.Sprint(now.Add(-time.Duration(ago)*time.Minute).UnixMilli()))
	}

	return fmt.Sprintf(`{"schema":{"refId":"A","fields":[{"name":"Time","type":"time"},
		{"name":"Value","type":"number","labels":{"job":%q},"config":{"displayNameFromDS":%q}}]},
		"data":{"values":[[%s],%s],"entities":[null,{"NaN":[1]}]}}`, name, name, strings.Join(times, ","), values)
}

func TestSettings(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	good := queryConfig("cpu", "up")

	var many []string
	for i := range maxQueries + 1 {
		many = append(many, queryConfig(fmt.Sprintf("q%d", i), "up"))
	}

	for _, config := range []string{
		`{"base_url":"https://grafana.example.com"}`,
		`{"base_url":"http://10.0.0.5:3000/grafana/","tls_skip_verify":true,"dashboard_tag":"home lab","starred_only":true,"queries":[]}`,
		`{"base_url":"https://g","queries":[` + good + `,` + queryConfig("cpu_2-x", "rate(x[5m])\n/ 2") + `]}`,
		`{"base_url":"https://g","queries":[` + strings.Join(many[:maxQueries], ",") + `]}`,
	} {
		require.NoError(t, driver.ValidateConfig(json.RawMessage(config)), config)
	}

	for config, want := range map[string]string{
		`{}`:                                    "base_url is needed",
		`{"base_url":"javascript:alert(1)"}`:    "http",
		`{"base_url":"https://a:hunter2@g"}`:    "password",
		`{"base_url":"https://g","token":"x"}`:  `no field "token"`,
		`{"base_url":"https://g","Queries":[]}`: `no field "Queries"`,
		`{"base_url":"https://g","queries":{}}`: "wrong type",
		`{"base_url":"https://g","dashboard_tag":"` + strings.Repeat("x", 101) + `"}`:                                          "dashboard_tag",
		`{"base_url":"https://g","queries":[` + strings.Join(many, ",") + `]}`:                                                 "at most 12",
		`{"base_url":"https://g","queries":[` + good + `,` + good + `]}`:                                                       `two queries have the id "cpu"`,
		`{"base_url":"https://g","queries":[null]}`:                                                                            "id of query 1",
		`{"base_url":"https://g","queries":["hunter2"]}`:                                                                       "query 1 must be an object",
		`{"base_url":"https://g","queries":[{"id":"a","Expr":"hunter2"}]}`:                                                     `the query 1 has no field "Expr"`,
		`{"base_url":"https://g","queries":[{"id":"a","password":"hunter2"}]}`:                                                 `no field "password"`,
		`{"base_url":"https://g","queries":[{"id":"A b","title":"t","datasource_uid":"p","expr":"up"}]}`:                       "id of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":" ","datasource_uid":"p","expr":"up"}]}`:                         "title of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"","expr":"up"}]}`:                          "datasource_uid of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"p","expr":" "}]}`:                          "expr of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"p","expr":"up","unit":"a\nb"}]}`:           "unit of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"p","expr":"up","legend":"a\u0000b"}]}`:     "legend of query 1",
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"p","expr":"up","expr2":"hunter2"}]}`:       `no field "expr2"`,
		`{"base_url":"https://g","queries":[{"id":"a","title":"t","datasource_uid":"p","expr":"up","legend":{"x":"secret"}}]}`: "wrong type",
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateConfig(json.RawMessage(config)), &invalid, config)
		assert.Contains(t, invalid.Reason, want, config)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, driver.ValidateSecret(json.RawMessage(tokenSecret)))

	for _, bad := range []string{
		`{}`, `{"service_account_token":""}`, `{"service_account_token":"hunter2 x"}`, `{"token":"hunter2"}`,
		`{"service_account_token":"hunter2","api_key":"hunter2"}`, `{"Service_account_token":"hunter2"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

// The token stays when something else is read, and goes when something else would read it.
func TestEndpoint(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	endpoint := func(raw string) string { return driver.Endpoint(json.RawMessage(raw)) }
	home := endpoint(`{"base_url":"https://grafana.example.com"}`)

	assert.Equal(t, home, endpoint(`{"base_url":"https://Grafana.example.com/","tls_skip_verify":false}`))
	assert.Equal(t, home, endpoint(`{"base_url":"https://grafana.example.com","dashboard_tag":"x","starred_only":true,"queries":[`+
		queryConfig("a", "up")+`]}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://grafana.example.com","tls_skip_verify":true}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"http://grafana.example.com"}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://grafana.example.com/other"}`))
	assert.NotEqual(t, home, endpoint(`{}`))
}

func TestConnection(t *testing.T) {
	t.Parallel()

	test := func(answers map[string]answer, secret string) (string, error) {
		f := newFake(t, answers)
		result, err := New(nil).Test(t.Context(), f.config(""), json.RawMessage(secret))

		if err == nil {
			assert.Positive(t, *result.LatencyMS)
		} else {
			assert.NotContains(t, err.Error(), "hunter2")
		}

		return result.Message, err
	}

	message, err := test(nil, tokenSecret)
	require.NoError(t, err)
	assert.Equal(t, "Grafana 12.1.0, organisation Main Org.", message)

	message, err = test(map[string]answer{"/api/org": {403, `{}`}}, tokenSecret)
	require.NoError(t, err)
	assert.Equal(t, "Grafana 12.1.0, which accepts the token", message)

	_, err = test(nil, `{"service_account_token":"glsa_hunter2-wrong"}`)
	require.ErrorContains(t, err, "token was not accepted")

	_, err = test(map[string]answer{"/api/health": {200, `{"status":"ok"}`}}, tokenSecret)
	require.ErrorIs(t, err, errNotGrafana)

	_, err = test(map[string]answer{"/api/health": {503, `{"database":"failing"}`}}, tokenSecret)
	require.ErrorContains(t, err, "not healthy")

	_, err = test(map[string]answer{"/api/org": {200, `{}`}}, tokenSecret)
	require.ErrorIs(t, err, errNotGrafana)
}

const rules = `{"status":"success","data":{"groups":[{"name":"g","file":"Homelab","rules":[
	{"uid":"r1","name":"DiskFull","type":"alerting","state":"firing","health":"ok","annotations":{"summary":"from the rule"},"alerts":[
		{"state":"Alerting","activeAt":"2026-01-15T11:30:00Z","labels":{"alertname":"DiskFull","host":"nas","grafana_folder":"Homelab","__alert_rule_uid__":"r1"},
		 "annotations":{"summary":"nas is full"}},
		{"state":"Alerting (NoData)","activeAt":"2026-01-15T10:00:00Z","labels":{"alertname":"DiskFull","host":"pve & co"},"annotations":{}},
		{"state":"Normal","activeAt":"0001-01-01T00:00:00Z","labels":{"alertname":"DiskFull","host":"ok"}}]},
	{"name":"Load","type":"alerting","state":"pending","health":"ok","alerts":[
		{"state":"Pending","activeAt":"2026-01-15T11:59:00Z","labels":{"__alert_rule_uid__":"r2"}}]},
	{"uid":"../evil","name":"Cooling","type":"alerting","state":"recovering","health":"ok","activeAt":"2026-01-15T11:00:00Z"},
	{"uid":"r4","name":"Fine","type":"alerting","state":"inactive","health":"ok","alerts":[]},
	{"uid":"r5","name":"Blind","type":"alerting","state":"inactive","health":"nodata"},
	{"uid":"r6","name":"Broken","type":"alerting","state":"inactive","health":"error","lastError":"bad token glsa_hunter2"},
	{"name":"job:up","type":"recording","health":"ok"}]}]}}`

func TestAlerts(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{"/api/prometheus/grafana/api/v1/rules": {200, rules}})
	result, found := poll(t, f, "")

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "2 alerts firing: DiskFull, Cooling", result.Reason)
	assert.Positive(t, *result.LatencyMS)
	assert.Equal(t, "12.1.0", found.Summary.Version)

	for name, count := range map[string]*int{
		"6 total": found.Summary.AlertsTotal, "2 firing": found.Summary.AlertsFiring, "1 pending": found.Summary.AlertsPending,
		"1 normal": found.Summary.AlertsNormal, "1 nodata": found.Summary.AlertsNoData, "1 error": found.Summary.AlertsError,
	} {
		require.NotNil(t, count, name)
		assert.Equal(t, name[:1], fmt.Sprint(*count), name)
	}

	values := metrics(result)
	assert.Equal(t, map[string]float64{
		"alerts_firing": 2, "alerts_pending": 1, "alerts_total": 6, "dashboards_count": 0, "datasources_count": 0,
	}, values)

	require.Len(t, found.Alerts, 4)

	names := make([]string, 0, len(found.Alerts))
	for _, one := range found.Alerts {
		names = append(names, one.State+" "+one.Name+" "+one.Reason)
	}

	assert.Equal(t, []string{"firing DiskFull nodata", "firing Cooling ", "firing DiskFull ", "pending Load "}, names)

	oldest, nas := found.Alerts[0], found.Alerts[2]
	assert.Equal(t, "from the rule", oldest.Summary)
	assert.Equal(t, "nas is full", nas.Summary)
	assert.Equal(t, map[string]string{"host": "nas"}, nas.Labels)
	assert.Equal(t, "Homelab", nas.Folder)
	assert.Equal(t, time.Date(2026, 1, 15, 11, 30, 0, 0, time.UTC), *nas.ActiveSince)
	assert.Equal(t, f.url+"/alerting/grafana/r1/view", nas.RuleURL)
	assert.Equal(t, f.url+"/alerting/grafana/r2/view", found.Alerts[3].RuleURL, "older versions name the rule in a label alone")
	assert.Empty(t, found.Alerts[1].RuleURL, "not a UID")

	silence, err := url.Parse(oldest.SilenceURL)
	require.NoError(t, err)
	assert.Equal(t, "/alerting/silence/new", silence.Path)
	assert.Equal(t, []string{"alertname=DiskFull", "host=pve & co"}, silence.Query()["matcher"])

	require.Len(t, found.Problems, 2)
	assert.Equal(t, "Broken", found.Problems[1].Name)
	assert.Equal(t, "bad token [hidden]", found.Problems[1].Message)
}

func TestAlertsWithoutTheRules(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules": {404, `{}`},
		"/api/alertmanager/grafana/api/v2/alerts": {200, `[
			{"labels":{"alertname":"DiskFull","host":"a","__alert_rule_uid__":"r1","grafana_folder":"Lab"},"annotations":{"description":"full"},
			 "startsAt":"2026-01-15T11:30:00Z","status":{"state":"active","silencedBy":[]}},
			{"labels":{"alertname":"DiskFull","host":"b","__alert_rule_uid__":"r1"},"startsAt":"2026-01-15T11:00:00Z",
			 "status":{"state":"suppressed","silencedBy":["s1"]}}]`},
	}), "")

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, 1, *found.Summary.AlertsFiring, "two alerts of one rule")
	assert.Nil(t, found.Summary.AlertsPending)
	assert.Nil(t, found.Summary.AlertsTotal)
	assert.NotContains(t, metrics(result), "alerts_total")
	require.Len(t, found.Alerts, 2)
	assert.True(t, found.Alerts[0].Silenced)
	assert.Equal(t, "full", found.Alerts[1].Summary)
	assert.Equal(t, "Lab", found.Alerts[1].Folder)
	assert.Empty(t, found.Notes)
}

// Not knowing whether something fires is not the same as nothing firing.
func TestWhatTheTokenMayNotSee(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules":    {403, `{}`},
		"/api/alertmanager/grafana/api/v2/alerts": {403, `{}`},
		"/api/search":      {500, `{"message":"broken glsa_hunter2"}`},
		"/api/datasources": {403, `{}`},
	}), "")

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "the alerts cannot be read: the service account may not read them", result.Reason)
	assert.Nil(t, found.Summary.AlertsFiring)
	assert.Nil(t, found.Summary.DashboardsCount)
	assert.Empty(t, metrics(result))
	assert.Equal(t, []note{
		{Part: "alerts", Message: "the service account may not read them"},
		{Part: "dashboards", Message: "answered 500 broken [hidden]"},
		{Part: "datasources", Message: "the service account may not read them"},
	}, found.Notes)

	result, _ = poll(t, newFake(t, map[string]answer{"/api/datasources": {403, `{}`}}), "")
	assert.Equal(t, domain.StatusOK, result.Status, "a viewer may not list the data sources, and does not have to")
}

func TestARefusedTokenIsAnError(t *testing.T) {
	t.Parallel()

	f := newFake(t, nil)
	_, err := New(nil).Poll(t.Context(), f.config(""), json.RawMessage(`{"service_account_token":"glsa_hunter2-wrong"}`))
	require.ErrorContains(t, err, "token was not accepted")
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestDashboardsAndDatasources(t *testing.T) {
	t.Parallel()

	var many []string
	for i := range 60 {
		many = append(many, fmt.Sprintf(`{"uid":"d%02d","title":"Board %02d","url":"/grafana/d/d%02d/board","tags":["a"]}`, i, i, i))
	}

	many = append(many, `{"uid":"zz","title":"Zebra","folderTitle":"Lab","isStarred":true,"url":"//evil.example/x"}`,
		`{"uid":"../../x","title":"","url":"javascript:alert(1)"}`)

	f := newFake(t, map[string]answer{
		"/api/search": {200, `[` + strings.Join(many, ",") + `]`},
		"/api/datasources": {200, `[{"uid":"p1","name":"Prometheus","type":"prometheus","isDefault":true,"url":"http://prom:9090",
			"basicAuthUser":"ada"},{"uid":"l1","name":"Loki","type":"loki"}]`},
	})
	result, found := poll(t, f, `,"dashboard_tag":"home lab","starred_only":true`)

	assert.Equal(t, domain.StatusOK, result.Status)
	assert.Empty(t, result.Reason)
	assert.Len(t, found.Dashboards, maxDashboards)
	assert.Equal(t, 62, *found.Summary.DashboardsCount)
	assert.Equal(t, dashboard{
		UID: "zz", Title: "Zebra", Folder: "Lab", Tags: []string{}, Starred: true, URL: f.url + "/d/zz",
	}, found.Dashboards[0], "what is starred comes first")
	assert.Equal(t, f.url+"/d/d00", found.Dashboards[1].URL)
	assert.NotContains(t, string(result.Payload), "evil.example")
	assert.NotContains(t, string(result.Payload), "prom:9090")
	assert.Equal(t, []datasource{
		{UID: "l1", Name: "Loki", Type: "loki"}, {UID: "p1", Name: "Prometheus", Type: "prometheus", IsDefault: true},
	}, found.Datasources)

	asked := f.requested("/api/search")
	require.Len(t, asked, 1)
	assert.Equal(t, "home lab", asked[0].Get("tag"))
	assert.Equal(t, "true", asked[0].Get("starred"))
	assert.Equal(t, "dash-db", asked[0].Get("type"))

	f = newFake(t, nil)
	_, _ = poll(t, f, "")
	assert.NotContains(t, f.requested("/api/search")[0], "starred")
	assert.NotContains(t, f.requested("/api/search")[0], "tag")
}

func TestQueries(t *testing.T) {
	t.Parallel()

	f := newFake(t, nil)
	f.queries = map[string]answer{
		"good": {200, `{"results":{"A":{"status":200,"frames":[` + series("b", []int{3, 2, 1, 0}, `[1,2.5,null,42.5]`) + `,` +
			series("a", []int{2, 1, 0}, `[7,8,null]`) + `]}}}`},
		"bad400":  {400, `{"results":{"A":{"error":"parse error at char 3, glsa_hunter2","status":400}}}`},
		"bad207":  {207, `{"results":{"A":{"error":"connection refused","status":502}}}`},
		"missing": {404, `{"message":"Data source not found"}`},
		"none":    {200, `{"results":{"A":{"status":200,"frames":[{"schema":{"fields":[]},"data":{"values":[]}}]}}}`},
		"old":     {200, `{"results":{"A":{"frames":[` + series("x", []int{40, 30}, `[1,2]`) + `]}}}`},
		"table":   {200, `{"results":{"A":{"frames":[{"schema":{"fields":[{"name":"n","type":"number"}]},"data":{"values":[[3]]}}]}}}`},
		"odd":     {200, `{"results":{}}`},
		"denied":  {403, `{"message":"no permission"}`},
	}

	order := []string{"good", "bad400", "bad207", "missing", "none", "old", "table", "odd", "denied"}

	configs := make([]string, 0, len(order))
	for _, name := range order {
		configs = append(configs, queryConfig(name, name))
	}

	result, found := poll(t, f, `,"queries":[`+strings.Join(configs, ",")+`]`)

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "5 metrics failed: Card bad400, Card bad207, Card missing and 2 more", result.Reason)
	assert.Equal(t, 9, found.Summary.QueriesTotal)
	assert.Equal(t, 5, found.Summary.QueriesFailed)

	cards := map[string]reading{}
	for i, card := range found.Queries {
		assert.Equal(t, order[i], card.ID, "in the order of the config")
		cards[card.ID] = card
	}

	good := cards["good"]
	assert.Equal(t, "%", good.Unit)
	assert.InDelta(t, 8, *good.Value, 0, "of the first by name, the last that is a number")
	assert.Equal(t, 2, good.SeriesTotal)
	assert.Equal(t, "a", good.Series[0].Name)
	assert.InDelta(t, 42.5, *good.Series[1].Value, 0)
	assert.Equal(t, []int64{now.Unix() - 120, now.Unix() - 60, now.Unix()}, good.Times)
	assert.Nil(t, good.Values[2])

	assert.Equal(t, "parse error at char 3, [hidden]", cards["bad400"].Error)
	assert.Equal(t, "connection refused", cards["bad207"].Error)
	assert.Contains(t, cards["missing"].Error, "Data source not found")
	assert.Contains(t, cards["denied"].Error, "may not query")
	assert.NotEmpty(t, cards["odd"].Error)
	assert.Empty(t, cards["none"].Error)
	assert.Nil(t, cards["none"].Value)
	assert.Nil(t, cards["old"].Value, "that was half an hour ago")
	assert.Len(t, cards["old"].Values, 2)
	assert.InDelta(t, 3, *cards["table"].Value, 0)

	values := metrics(result)
	assert.InDelta(t, 8, values["query.good"], 0)
	assert.InDelta(t, 3, values["query.table"], 0)

	for _, name := range []string{"bad400", "none", "old", "odd"} {
		assert.NotContains(t, values, "query."+name)
	}

	require.Len(t, f.sent, len(order))
	assert.Equal(t, map[string]any{"uid": "prom"}, f.sent[0]["datasource"])
	assert.Equal(t, "A", f.sent[0]["refId"])
}

func TestLegends(t *testing.T) {
	t.Parallel()

	f := newFake(t, nil)
	f.queries["up"] = answer{200, `{"results":{"A":{"frames":[` + series("ugly{}", []int{0}, `[1]`) + `]}}}`}

	name := func(legend string) string {
		_, found := poll(t, f, `,"queries":[{"id":"a","title":"t","datasource_uid":"p","expr":"up","legend":"`+legend+`"}]`)

		return found.Queries[0].Series[0].Name
	}

	assert.Equal(t, "Servers", name("Servers"))
	assert.Equal(t, "ugly{}", name("{{job}}"), "filled in by the data source")
	assert.Equal(t, "ugly{}", name(""))
}

func TestSearchItems(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules": {200, rules},
		"/api/search":                          {200, `[{"uid":"d1","title":"Nodes","folderTitle":"Lab","tags":["linux"]},{"uid":"?","title":"Odd"}]`},
	})
	result, _ := poll(t, f, "")
	connector := domain.Connector{ID: uuid.New(), Name: "Home"}
	page := "/grafana?connector=" + connector.ID.String()

	items := New(nil).SearchItems(result.Payload, connector)
	require.Len(t, items, 5)

	assert.Equal(t, page, items[0].URL)
	assert.Equal(t, domain.SearchItem{
		Kind: "dashboard", Title: "Nodes", Subtitle: "Lab · Home", URL: f.url + "/d/d1", Keywords: []string{"grafana", "linux"},
	}, items[1])
	assert.Equal(t, page, items[2].URL, "without a UID there is only the page")
	assert.Equal(t, "alert", items[3].Kind)
	assert.Equal(t, "DiskFull", items[3].Title)
	assert.Equal(t, page+"&alert=DiskFull", items[3].URL)
	assert.Contains(t, items[3].Keywords, "pve & co")
	assert.Equal(t, "Cooling", items[4].Title)

	assert.Empty(t, New(nil).SearchItems(json.RawMessage(`{}`), connector))
	assert.Empty(t, New(nil).SearchItems(json.RawMessage(`[]`), connector))
}

// Grafana sends an alert about a rule without a result, although the rule itself is not firing.
func TestRulesWithoutAResultFireToo(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules": {200, `{"data":{"groups":[{"file":"Lab","rules":[
			{"uid":"r1","name":"Broken","type":"alerting","state":"inactive","health":"error","alerts":[
				{"state":"Error","activeAt":"2026-01-15T11:00:00Z","labels":{"alertname":"Broken"}}]},
			{"uid":"r2","name":"Quiet","type":"alerting","state":"inactive","health":"nodata","alerts":[
				{"state":"Normal (NoData)","labels":{"alertname":"Quiet"}}]}]}]}}`},
	}), "")

	assert.Equal(t, "1 alert firing: Broken", result.Reason)
	assert.Equal(t, 1, *found.Summary.AlertsFiring)
	assert.Equal(t, 0, *found.Summary.AlertsError)
	assert.Equal(t, 1, *found.Summary.AlertsNoData, "told to stay normal")
	require.Len(t, found.Alerts, 1)
	assert.Equal(t, "error", found.Alerts[0].Reason)
	assert.Len(t, found.Problems, 2)
}

func TestSilencedAlertsAreMarked(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules": {200, `{"data":{"groups":[{"rules":[{"uid":"r1","name":"Disk","state":"firing","alerts":[
			{"state":"Alerting","labels":{"alertname":"Disk","host":"a","empty":""}},
			{"state":"Alerting","labels":{"alertname":"Disk","host":"b"}},
			{"state":"Error","labels":{"alertname":"Disk","host":"c"}}]}]}]}}`},
		"/api/alertmanager/grafana/api/v2/alerts": {200, `[
			{"labels":{"alertname":"Disk","host":"a","__alert_rule_uid__":"r1"},"status":{"silencedBy":["s"]}},
			{"labels":{"alertname":"Disk","host":"b","__alert_rule_uid__":"r1"},"status":{"silencedBy":[]}},
			{"labels":{"alertname":"DatasourceError","rulename":"Disk","host":"c","datasource_uid":"p","ref_id":"A","__alert_rule_uid__":"r1"},
			 "status":{"silencedBy":["s"]}}]`},
	})
	_, found := poll(t, f, "")

	silenced := map[string]bool{}
	for _, one := range found.Alerts {
		silenced[one.Labels["host"]] = one.Silenced
	}

	assert.Equal(t, map[string]bool{"a": true, "b": false, "c": true}, silenced)
}

func TestNoLinkHasTheTokenInIt(t *testing.T) {
	t.Parallel()

	_, found := poll(t, newFake(t, map[string]answer{
		"/api/prometheus/grafana/api/v1/rules": {200, `{"data":{"groups":[{"rules":[{"uid":"r1","name":"Odd","state":"firing","alerts":[
			{"state":"Alerting","labels":{"request":"Bearer glsa_hunter2"}}]}]}]}}`},
	}), "")

	require.Len(t, found.Alerts, 1)
	assert.Empty(t, found.Alerts[0].SilenceURL)
	assert.Equal(t, "Bearer [hidden]", found.Alerts[0].Labels["request"])
}

func TestWhatStrangersSee(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{"/api/prometheus/grafana/api/v1/rules": {200, `{"status":"success","data":{"groups":[
		{"name":"g","file":"Secret folder","rules":[
			{"name":"Disk full","uid":"rule-1","state":"firing","health":"ok","type":"alerting","alerts":[
				{"state":"Alerting","activeAt":"2026-01-15T11:00:00Z","labels":{"alertname":"Disk full","instance":"10.0.0.5:9100"},
					"annotations":{"summary":"nas is full"}}]},
			{"name":"Quiet","uid":"rule-2","state":"inactive","health":"ok","type":"alerting"}]}]}}`}})
	f.queries["sum(secret_metric)"] = answer{200, `{"results":{"A":{"frames":[` + series("10.0.0.5:9100", []int{2, 1}, "[41,42]") + `]}}}`}
	f.queries["broken(secret_metric)"] = answer{400, `{"results":{"A":{"error":"parse error in broken(secret_metric)"}}}`}

	more := `,"queries":[` + queryConfig("cpu", "sum(secret_metric)") + `,` + queryConfig("bad", "broken(secret_metric)") + `]`
	result, _ := poll(t, f, more)
	private := []string{"secret_metric", "10.0.0.5", "Secret folder", "rule-1", "nas is full", "prom", "parse error", "127.0.0.1", f.url}

	view, raw := embedtest.Show(t, New(nil), "grafana_alerts", domain.EmbedConfig{}, f.config(more), result)
	require.NotNil(t, view.Alerts)
	assert.Equal(t, "degraded", view.Status)
	assert.Equal(t, []int{1, 0, 1}, []int{*view.Alerts.Firing, *view.Alerts.Pending, *view.Alerts.OK})

	for _, text := range append(private, "Disk full") {
		assert.NotContains(t, raw, text)
	}

	view, raw = embedtest.Show(t, New(nil), "grafana_alerts", domain.EmbedConfig{ShowAlertNames: true}, f.config(more), result)
	assert.Equal(t, []string{"Disk full"}, view.Alerts.Names)

	for _, text := range private {
		assert.NotContains(t, raw, text)
	}

	view, raw = embedtest.Show(t, New(nil), "grafana_metric", domain.EmbedConfig{QueryID: "cpu"}, f.config(more), result)
	require.NotNil(t, view.Metric)
	assert.Equal(t, "ok", view.Status, "what else fails is not its business")
	assert.Equal(t, "Card cpu", view.Metric.Title)
	assert.Equal(t, "%", view.Metric.Unit)
	assert.InDelta(t, 42, *view.Metric.Value, 0)
	assert.Len(t, view.Metric.Timestamps, 2)
	assert.Len(t, view.Metric.Values, 2)

	for _, text := range private {
		assert.NotContains(t, raw, text)
	}

	view, raw = embedtest.Show(t, New(nil), "grafana_metric", domain.EmbedConfig{QueryID: "bad"}, f.config(more), result)
	assert.Equal(t, "error", view.Status)

	for _, text := range private {
		assert.NotContains(t, raw, text)
	}
}
