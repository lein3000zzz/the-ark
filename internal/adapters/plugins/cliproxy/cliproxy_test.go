package cliproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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
	key       = "mgmt-hunter2"
	keySecret = `{"management_key":"mgmt-hunter2"}`

	filesPath    = "/v0/management/auth-files"
	usagePath    = "/v0/management/usage"
	keysPath     = "/v0/management/api-key-usage"
	quotaPath    = "/v0/management/quota/fetch"
	settingPath  = "/v0/management/usage-statistics-enabled"
	inFlightPath = "/v8/management/observability/requests/in-flight"
)

var now = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

type answer struct {
	status int
	body   string
}

// fake is a proxy that has the endpoints a test names, and answers 404 to everything else, as the
// versions without them do.
type fake struct {
	url string

	mu      sync.Mutex
	answers map[string]answer
	// quotas are the answers by index.
	quotas map[string]answer
	asked  map[string]int
	// sent are the requests that were not for reading, with their bodies.
	sent  []string
	wrong int
}

func newFake(t *testing.T, answers map[string]answer) *fake {
	t.Helper()

	f := &fake{answers: answers, quotas: map[string]answer{}, asked: map[string]int{}}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	f.url = server.URL

	return f
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	w.Header().Set("X-CPA-VERSION", "v8.1.39")

	if r.Header.Get("Authorization") != "Bearer "+key {
		f.wrong++

		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid management key"}`))

		return
	}

	f.asked[r.URL.Path]++
	raw, _ := io.ReadAll(r.Body)

	// Some answers depend on the query, or are for something else than reading.
	given, ok := f.answers[r.URL.RequestURI()]
	if !ok {
		given, ok = f.answers[r.URL.Path]
	}

	if r.URL.Path == quotaPath && r.Method == http.MethodPost {
		var body map[string]string

		_ = json.Unmarshal(raw, &body)
		given, ok = f.quotas[strings.TrimSuffix(body["auth_index"]+" "+body["plugin_id"], " ")]
	} else if r.Method != http.MethodGet {
		f.sent = append(f.sent, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(raw)))
		given, ok = f.answers[r.Method+" "+r.URL.Path]
	}

	if !ok {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	w.WriteHeader(given.status)
	_, _ = w.Write([]byte(given.body))
}

func (f *fake) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.asked[path]
}

func (f *fake) config() json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"base_url":%q}`, f.url))
}

func files(entries ...string) answer {
	return answer{200, `{"observed_at":"2026-01-15T12:00:00Z","files":[` + strings.Join(entries, ",") + `]}`}
}

// newDriver returns a driver with a clock that a test can turn.
func newDriver() (*Driver, *time.Time) {
	driver, clock := New(nil), now
	driver.now = func() time.Time { return clock }

	return driver, &clock
}

func pollWith(t *testing.T, driver *Driver, f *fake) (ports.PollResult, payload) {
	t.Helper()

	result, err := driver.Poll(t.Context(), f.config(), json.RawMessage(keySecret))
	require.NoError(t, err)
	assert.NotContains(t, string(result.Payload)+result.Reason, "hunter2")
	assert.Zero(t, f.count("/v0/management/usage-queue"), "reading it takes the records away from others")

	var found payload
	require.NoError(t, json.Unmarshal(result.Payload, &found))

	return result, found
}

func poll(t *testing.T, f *fake) (ports.PollResult, payload) {
	t.Helper()

	driver, _ := newDriver()

	return pollWith(t, driver, f)
}

func metrics(result ports.PollResult) map[string]float64 {
	values := map[string]float64{}
	for _, sample := range result.Samples {
		values[sample.Key] = sample.Value
	}

	return values
}

func TestSettings(t *testing.T) {
	t.Parallel()

	driver := New(nil)

	for _, good := range []string{`{"base_url":"http://10.0.0.5:8317"}`, `{"base_url":"https://proxy.example.com/","tls_skip_verify":true}`} {
		require.NoError(t, driver.ValidateConfig(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`{}`, `{"base_url":"proxy"}`, `{"base_url":"https://u:hunter2@proxy"}`, `{"base_url":"https://proxy","management_key":"hunter2"}`,
		`{"base_url":"https://proxy","Base_url":"https://hunter2"}`, `{"base_url":"https://proxy","tls_skip_verify":"yes"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateConfig(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, driver.ValidateSecret(json.RawMessage(keySecret)))

	for _, bad := range []string{
		`{}`, `{"management_key":""}`, `{"management_key":"hunter2 "}`, `{"key":"hunter2"}`, `{"management_key":"hunter2","x":1}`,
		`{"Management_Key":"hunter2"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

func TestEndpoint(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	endpoint := func(raw string) string { return driver.Endpoint(json.RawMessage(raw)) }
	home := endpoint(`{"base_url":"https://proxy.example.com"}`)

	assert.Equal(t, home, endpoint(`{"base_url":"https://PROXY.example.com/","tls_skip_verify":false}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://proxy.example.com","tls_skip_verify":true}`))
	assert.NotEqual(t, home, endpoint(`{"base_url":"https://proxy.example.com:8317"}`))
	assert.NotEqual(t, home, endpoint(`{}`))
}

func TestConnection(t *testing.T) {
	t.Parallel()

	test := func(answers map[string]answer, secret string) (string, error) {
		f := newFake(t, answers)
		result, err := New(nil).Test(t.Context(), f.config(), json.RawMessage(secret))

		if err == nil {
			assert.Positive(t, *result.LatencyMS)
		} else {
			assert.NotContains(t, err.Error(), "hunter2")
		}

		return result.Message, err
	}

	on := map[string]answer{settingPath: {200, `{"usage-statistics-enabled":true}`}}

	message, err := test(on, keySecret)
	require.NoError(t, err)
	assert.Equal(t, "CLIProxyAPI 8.1.39, which accepts the key, with usage statistics on", message)

	_, err = test(on, `{"management_key":"wrong-hunter2"}`)
	require.ErrorContains(t, err, "the management key was not accepted: answered 401 invalid management key")

	_, err = test(nil, keySecret)
	require.ErrorContains(t, err, "management API is off")

	_, err = test(map[string]answer{settingPath: {403, `{"error":"remote management disabled"}`}}, keySecret)
	require.EqualError(t, err, "answered 403 remote management disabled")

	_, err = test(map[string]answer{settingPath: {200, `{}`}}, keySecret)
	require.ErrorIs(t, err, errNotProxy)
}

// Five wrong keys shut an address out for half an hour, the right key included.
func TestAWrongKeyIsNotTriedOverAndOver(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{filesPath: files(), settingPath: {200, `{"usage-statistics-enabled":true}`}})
	driver, clock := newDriver()
	try := func(secret string) error {
		_, err := driver.Poll(t.Context(), f.config(), json.RawMessage(secret))

		return err
	}

	const wrong = `{"management_key":"wrong-hunter2"}`

	require.ErrorContains(t, try(wrong), "was not accepted")
	assert.Equal(t, 1, f.wrong, "one request, not one for each endpoint")

	err := try(wrong)
	require.ErrorContains(t, err, "tried again at 16:00 UTC")
	assert.Equal(t, 1, f.wrong)
	require.NoError(t, try(keySecret), "another key is tried at once")

	_, err = driver.Test(t.Context(), f.config(), json.RawMessage(wrong))
	require.Error(t, err)
	assert.Equal(t, 2, f.wrong, "a test is for trying")

	*clock = clock.Add(refusalPause)

	require.ErrorContains(t, try(wrong), "401")
	assert.Equal(t, 3, f.wrong)
}

func TestAccounts(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		filesPath: files(
			// As newer versions write it, with the cooldowns in a list.
			`{"auth_index":"a1","provider":"Acme","email":"ada@example.com","status":"active","success":90,"failed":10,
			  "updated_at":"2026-01-15T11:00:00.123456789Z","cooldowns":[
				{"scope":"model","model_key":"big-1","reason":"transient_error","retry_at":"2026-01-15T12:01:00Z"},
				{"scope":"model","model_key":"old-1","reason":"quota","retry_at":"2026-01-15T11:01:00Z"}]}`,
			`{"auth_index":"a2","provider":"acme","email":"bob@example.com","status":"error","unavailable":true,"cooldowns":[
				{"scope":"credential","reason":"credential_quota","retry_at":"2026-01-15T14:00:00Z"}]}`,
			// As older versions do, without that list.
			`{"auth_index":3,"type":"globex","name":"globex-carl.json","status":"error","unavailable":true,
			  "status_message":"{\"error\":{\"message\":\"limit reached, Bearer abc.hunter2\"}}","next_retry_after":"2026-01-15T12:30:00Z"}`,
			`{"id":"over","provider":"globex","label":"Over","status":"error","unavailable":true,"status_message":"quota exhausted",
			  "next_retry_after":"2026-01-15T11:30:00Z","last_refresh":"2026-01-14T00:00:00Z"}`,
			`{"id":"broken","provider":"globex","label":"Broken","status":"error","unavailable":true,"status_message":"unauthorized"}`,
			`{"id":"off","provider":"globex","label":"Off","status":"error","disabled":true,"unavailable":true}`,
			`{"id":"new","provider":"globex","label":"New","status":"pending"}`,
		),
	}))

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "2 accounts with an error: Broken, New; 2 accounts cooling down: bob@example.com, globex-carl", result.Reason)

	byLabel := map[string]*account{}
	for _, one := range found.Accounts {
		byLabel[one.Label] = one
	}

	require.Len(t, byLabel, 7)

	for label, want := range map[string]string{
		"ada@example.com": statusActive, "bob@example.com": statusCooldown, "globex-carl": statusCooldown, "Over": statusActive,
		"Broken": statusError, "Off": statusDisabled, "New": statusError,
	} {
		assert.Equal(t, want, byLabel[label].Status, label)
	}

	ada := byLabel["ada@example.com"]
	assert.Equal(t, "acme", ada.Provider)
	assert.Equal(t, int64(100), ada.Requests)
	assert.Equal(t, 11, ada.UpdatedAt.Hour())
	require.Len(t, ada.Models, 1, "the other one is over")
	assert.Equal(t, "transient error", ada.Models[0].Reason)

	assert.Equal(t, "credential quota", byLabel["bob@example.com"].Message)
	assert.Equal(t, 14, byLabel["bob@example.com"].RetryAt.Hour())
	assert.Equal(t, "limit reached, [hidden]", byLabel["globex-carl"].Message)
	assert.Equal(t, "3", byLabel["globex-carl"].ID)
	assert.Empty(t, byLabel["Over"].Message)
	assert.Equal(t, 14, byLabel["Over"].UpdatedAt.Day())

	values := metrics(result)
	assert.InDelta(t, 7, values["accounts_total"], 0)
	assert.InDelta(t, 2, values["accounts_healthy"], 0)
	assert.InDelta(t, 2, values["accounts_cooldown"], 0)
	assert.InDelta(t, 100, values["requests_total"], 0)
	assert.InDelta(t, 10, values["error_rate_pct"], 0)
	assert.NotContains(t, values, "in_flight", "this version does not say")
	assert.NotContains(t, values, "tokens_total")
	assert.Nil(t, found.Usage.TokensTotal)
	assert.Empty(t, found.Notes, "what a version does not have is no failure")
	assert.Equal(t, "8.1.39", found.Summary.Version)
}

func quotaOf(index, at, signals string) string {
	return fmt.Sprintf(`{"auth_index":%q,"provider":"acme","email":"%s@example.com","status":"active",
		"quota":{"observed_at":%q,"signals":{%s}}}`, index, index, at, signals)
}

func TestQuotasThatProvidersSend(t *testing.T) {
	t.Parallel()

	reset := now.Add(2 * time.Hour).Unix()
	result, found := poll(t, newFake(t, map[string]answer{filesPath: files(
		quotaOf("a", "2026-01-15T11:59:00Z", fmt.Sprintf(`"Acme-Ratelimit-Unified-5h-Utilization":"0.955",
			"Acme-Ratelimit-Unified-5h-Reset":"%d","Acme-Ratelimit-Unified-7d_large-Utilization":"0.25",
			"Acme-Ratelimit-Unified-Overage-Utilization":"1.0","Acme-Ratelimit-Unified-Status":"allowed"`, reset)),
		quotaOf("b", "2026-01-15T11:59:00Z", `"X-Acme-Plan-Type":"pro","X-Acme-Primary-Used-Percent":"51","X-Acme-Primary-Window-Minutes":"300",
			"X-Acme-Primary-Reset-After-Seconds":"3600","X-Acme-Secondary-Used-Percent":"0","X-Acme-Secondary-Window-Minutes":"0",
			"X-Acme-Fox-Limit-Name":"Small models","X-Acme-Fox-Secondary-Used-Percent":"35","X-Acme-Fox-Secondary-Window-Minutes":"10080",
			"X-Acme-Code-Review-Primary-Used-Percent":"NaN","X-Acme-Code-Review-Secondary-Used-Percent":"140"`),
		quotaOf("c", "2026-01-15T08:00:00Z", `"daily_quota_remaining_percent":"3%","daily_quota_reset_at":"2026-01-15T09:00:00Z",
			"weekly_quota_remaining_percent":"60%","plan":"team"`),
		`{"auth_index":"d","provider":"globex","status":"disabled","disabled":true,
			"quota":{"observed_at":"2026-01-15T11:59:00Z","signals":{"X-Globex-Primary-Used-Percent":"100"}}}`,
		`{"auth_index":"e","provider":"globex","label":"E","status":"active","quota":{"signals":{}},"model_quotas":{
			"m1":{"observed_at":"2026-01-15T11:00:00Z","signals":{"X-Globex-Primary-Used-Percent":"10"}},
			"m2":{"observed_at":"2026-01-15T11:30:00Z","signals":{"X-Globex-Primary-Used-Percent":"20"}}}}`,
		quotaOf("f", "2026-01-15T08:00:00Z", fmt.Sprintf(`"Acme-5h-Utilization":"1","Acme-5h-Reset":"%d"`, now.Unix()-60)),
	)}))

	windows := map[string]quotaWindow{}
	for _, one := range found.Quotas {
		windows[one.AccountID+" "+one.name()] = one
	}

	left := map[string]float64{}
	for name, one := range windows {
		left[name] = one.RemainingPct
	}

	assert.Equal(t, map[string]float64{
		"a 5h": 4.5, "a 7d large": 75, "b 5h": 49, "b Small models 7d": 65, "b code review secondary": 0,
		"c weekly": 60, "d primary": 0, "e primary": 80, "f 5h": 100,
	}, left)

	assert.Equal(t, reset, windows["a 5h"].ResetsAt.Unix())
	assert.Equal(t, time.Date(2026, 1, 15, 12, 59, 0, 0, time.UTC), *windows["b 5h"].ResetsAt)
	assert.NotContains(t, windows, "c daily", "it ended three hours ago, and nobody has said anything since")
	assert.True(t, windows["f 5h"].Renewed, "any answer since then would have said something")
	assert.True(t, windows["d primary"].Disabled)

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Equal(t, "quota almost used up: a@example.com 5h (4% left), b@example.com code review secondary (0% left)", result.Reason)

	values := metrics(result)
	assert.InDelta(t, 0, values["quota.acme.remaining_pct"], 0)
	assert.InDelta(t, 80, values["quota.globex.remaining_pct"], 0, "not that of an account that is off")

	require.Len(t, found.Summary.LowestQuotas, 2)
	assert.Equal(t, "b@example.com", found.Summary.LowestQuotas[0].Account)

	plans := map[string]string{}
	for _, one := range found.Accounts {
		plans[one.ID] = one.Plan
	}

	assert.Equal(t, "pro", plans["b"])
	assert.Equal(t, "team", plans["c"])
}

func TestQuotasThatTheProxyAsksFor(t *testing.T) {
	t.Parallel()

	entry := func(index string) string {
		return fmt.Sprintf(`{"auth_index":%q,"provider":"odd one","label":%q,"status":"active","supports_quota":true,
			"quota_probe":{"header":{"X":"hunter2"}}}`, index, index)
	}

	f := newFake(t, map[string]answer{filesPath: files(entry("camel"), entry("snake"), entry("none"), entry("bad"))})
	f.quotas = map[string]answer{
		"camel": {200, `{"subscription":{"plan":"gold"},"groups":[{"displayName":"Chat","buckets":[
			{"window":"5h","remainingFraction":0.5,"resetTime":"2026-01-15T13:00:00Z"},{"window":"no number"}]}]}`},
		"snake": {200, `{"subscription":{"tier_name":"silver"},"groups":[{"display_name":"Chat","buckets":[
			{"window":"5h","remaining_fraction":0.05,"reset_time":1768482000}]}]}`},
		"none": {501, `{"error":"no quota provider available for credential"}`},
		"bad":  {502, `{"error":"failed to fetch quota: sk-hunter2hunter2"}`},
	}

	driver, clock := newDriver()
	result, found := pollWith(t, driver, f)

	require.Len(t, found.Quotas, 2)
	assert.InDelta(t, 50, found.Quotas[0].RemainingPct, 0)
	assert.InDelta(t, 5, found.Quotas[1].RemainingPct, 0)
	assert.Equal(t, int64(1768482000), found.Quotas[1].ResetsAt.Unix())
	assert.Equal(t, []note{{Part: "quotas", Message: "no answer about bad"}}, found.Notes)
	assert.InDelta(t, 5, metrics(result)["quota.odd_one.remaining_pct"], 0)
	assert.Equal(t, "silver", found.Accounts[3].Plan)
	assert.Equal(t, 4, f.count(quotaPath))

	f.mu.Lock()
	f.quotas["camel"] = answer{502, `{}`}
	f.mu.Unlock()

	*clock = clock.Add(quotaFresh - time.Second)
	_, _ = pollWith(t, driver, f)
	assert.Equal(t, 4, f.count(quotaPath), "each of these is a question to a provider")

	*clock = clock.Add(time.Second)
	_, found = pollWith(t, driver, f)
	assert.Equal(t, 8, f.count(quotaPath))
	assert.Len(t, found.Quotas, 2, "what was known stays for a while")
	assert.Equal(t, "no answer about camel, bad", found.Notes[0].Message)

	*clock = clock.Add(quotaKept)
	_, found = pollWith(t, driver, f)
	assert.Len(t, found.Quotas, 1, "but not for good")
}

func TestNotAllQuotasAreAskedForAtOnce(t *testing.T) {
	t.Parallel()

	var entries []string
	for i := range 20 {
		entries = append(entries, fmt.Sprintf(`{"auth_index":"%02d","provider":"acme","status":"active","supports_quota":true}`, i))
	}

	f := newFake(t, map[string]answer{filesPath: files(entries...)})
	for i := range 20 {
		f.quotas[fmt.Sprintf("%02d", i)] = answer{200, `{"groups":[{"buckets":[{"window":"5h","remainingFraction":1}]}]}`}
	}

	driver, _ := newDriver()

	for _, want := range []int{8, 16, 20, 20} {
		_, found := pollWith(t, driver, f)
		assert.Len(t, found.Quotas, want)
		assert.Equal(t, want, f.count(quotaPath))
	}
}

func buckets(success, failed int) string {
	return strings.Repeat(`{"time":"x","success":0,"failed":50},`, 14) + fmt.Sprintf(`{"time":"y","success":%d,"failed":%d}`, success, failed)
}

func TestNewVersion(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		inFlightPath: {200, `{"in_flight":3,"oldest_started_at":"2026-01-15T11:58:00Z","by_provider":{"acme":2,"globex":1}}`},
		filesPath: files(
			`{"auth_index":"a","provider":"acme","label":"A","status":"active","success":100,"failed":20,"recent_requests":[`+buckets(7, 3)+`]}`,
			`{"auth_index":"k","provider":"acme","status":"active","runtime_only":true,"account_type":"api_key",
			  "account":"sk-hunter2-runtime","success":5,"failed":5}`,
		),
		keysPath: {200, `{"acme":{"https://api.acme.example/v1|sk-hunter2-runtime":{"success":5,"failed":5,"recent_requests":[]},
			"https://api.acme.example/v1|sk-hunter2-other":{"success":50,"failed":0,"recent_requests":[` + buckets(4, 0) + `]}},
			"globex":{"|hunter2":{"success":0,"failed":0}}}`},
	}))

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Contains(t, result.Reason, "of the requests of the last hour failed")

	// Six buckets: the last one, and five of the fourteen before it.
	assert.Equal(t, int64(10+4+2*5*50), found.Usage.Recent.Requests)
	assert.Equal(t, int64(3+2*5*50), found.Usage.Recent.Failed)

	values := metrics(result)
	assert.InDelta(t, 3, values["in_flight"], 0)
	assert.InDelta(t, 180, values["requests_total"], 0, "the key that is in both lists counts once")
	assert.InDelta(t, 25, values["requests_failed"], 0)
	assert.InDelta(t, 13.89, values["error_rate_pct"], 0)
	assert.Contains(t, values, "recent_error_rate_pct")
	assert.NotContains(t, values, "tokens_total")

	assert.Equal(t, map[string]int64{"acme": 2, "globex": 1}, found.InFlight.ByProvider)
	assert.Equal(t, 58, found.InFlight.OldestStartedAt.Minute())

	require.Len(t, found.Usage.Keys, 3)
	assert.Equal(t, keyUsage{
		Name: "sk-h…", Kind: "provider", Provider: "acme", Host: "api.acme.example", Requests: 50,
	}, found.Usage.Keys[0])
	assert.Equal(t, "sk-h… (2)", found.Usage.Keys[1].Name)
	assert.Equal(t, "h…", found.Usage.Keys[2].Name)
	assert.Equal(t, "sk-h…", found.Accounts[1].Label)
}

func TestOldVersion(t *testing.T) {
	t.Parallel()

	detail := func(at string, failed bool) string {
		return fmt.Sprintf(`{"timestamp":%q,"source":"ada","auth_index":"a","failed":%t,"tokens":{"input_tokens":10,"output_tokens":5,
			"reasoning_tokens":2,"cached_tokens":3,"total_tokens":17}}`, at, failed)
	}
	old, recent := "2026-01-15T01:00:00Z", "2026-01-15T11:50:00.5+00:00"

	result, found := poll(t, newFake(t, map[string]answer{
		filesPath: files(`{"auth_index":"a","provider":"acme","label":"A","status":"error","status_message":"refused client-hunter2-key-1"}`),
		usagePath: {200, `{"failed_requests":2,"usage":{"total_requests":6,"success_count":4,"failure_count":2,"total_tokens":102,"apis":{
			"client-hunter2-key-1":{"total_requests":4,"total_tokens":68,"models":{
				"big-1":{"total_requests":3,"total_tokens":51,"details":[` + detail(old, true) + `,` + detail(recent, false) + `,` + detail(recent, true) + `]},
				"small-1":{"total_requests":1,"total_tokens":17,"details":[` + detail(old, false) + `]}}},
			"POST /v1/messages":{"total_requests":1,"total_tokens":17,"models":{"big-1":{"total_requests":1,"total_tokens":17,"details":[]}}},
			"acme":{"total_requests":1,"total_tokens":17,"models":{"small-1":{"total_requests":1,"total_tokens":17}}}}}}`},
	}))

	assert.Equal(t, "1 account with an error: A", result.Reason, "two requests are too few to judge by")
	assert.Equal(t, "refused [hidden]", found.Accounts[0].Message, "a key from another answer")

	values := metrics(result)
	assert.InDelta(t, 6, values["requests_total"], 0)
	assert.InDelta(t, 2, values["requests_failed"], 0)
	assert.InDelta(t, 33.33, values["error_rate_pct"], 0)
	assert.InDelta(t, 50, values["recent_error_rate_pct"], 0)
	assert.InDelta(t, 102, values["tokens_total"], 0)

	assert.Equal(t, int64(40), *found.Usage.TokensInput)
	assert.Equal(t, int64(20), *found.Usage.TokensOutput)
	assert.Equal(t, int64(12), *found.Usage.TokensCached)
	assert.Equal(t, int64(8), *found.Usage.TokensReasoning)

	require.Len(t, found.Usage.Models, 2)
	assert.Equal(t, modelUsage{
		Model: "big-1", Requests: 4, Failed: 2, ErrorRatePct: 50, TokensTotal: 68, TokensInput: 30, TokensOutput: 15, TokensCached: 9,
	}, found.Usage.Models[0])

	names := make([]string, 0, len(found.Usage.Keys))
	for _, one := range found.Usage.Keys {
		names = append(names, one.Name)
	}

	assert.Equal(t, []string{"clien…", "POST /v1/messages", "acme"}, names)
	assert.Equal(t, int64(68), *found.Usage.Keys[0].TokensTotal)
}

func TestStatisticsThatAreTurnedOff(t *testing.T) {
	t.Parallel()

	_, found := poll(t, newFake(t, map[string]answer{
		filesPath: files(`{"auth_index":"a","provider":"acme","success":3,"failed":1}`),
		usagePath: {200, `{"usage":{"total_requests":0,"apis":{}}}`},
	}))

	assert.Equal(t, int64(4), *found.Usage.RequestsTotal)
	assert.Nil(t, found.Usage.TokensTotal, "not counted, which is not zero")
}

func TestPartsThatFail(t *testing.T) {
	t.Parallel()

	result, found := poll(t, newFake(t, map[string]answer{
		filesPath:    {500, `{"error":"failed to read auth dir, token=hunter2hunter2"}`},
		inFlightPath: {200, `{"in_flight":0,"by_provider":{}}`},
		usagePath:    {200, `<html>`},
		keysPath:     {503, `{"error":"core auth manager unavailable"}`},
	}))

	assert.Equal(t, domain.StatusDegraded, result.Status)
	assert.Contains(t, result.Reason, "the accounts cannot be read: answered 500 failed to read auth dir, [hidden]")
	assert.Len(t, found.Notes, 3)
	assert.Equal(t, map[string]float64{"in_flight": 0}, metrics(result))
	assert.Nil(t, found.Summary.AccountsTotal)

	for body, want := range map[string]string{
		`{}`: "not the management API", `<html>`: "check the address", `{"files":{}}`: "check the address",
	} {
		f := newFake(t, map[string]answer{filesPath: {200, body}})
		_, err := New(nil).Poll(t.Context(), f.config(), json.RawMessage(keySecret))
		require.ErrorContains(t, err, want, body)
	}

	f := newFake(t, map[string]answer{filesPath: {500, `{}`}})
	_, err := New(nil).Poll(t.Context(), f.config(), json.RawMessage(keySecret))
	require.ErrorContains(t, err, "answered 500")

	_, err = New(nil).Poll(t.Context(), json.RawMessage(`{"base_url":"http://127.0.0.1:1"}`), json.RawMessage(keySecret))
	require.Error(t, err)
}

func TestClean(t *testing.T) {
	t.Parallel()

	h := hider{}.with([]string{"home-key", "ab"})

	for text, want := range map[string]string{
		"about home-key":                       "about [hidden]",
		"a fine message, with GPU-5.3-large":   "a fine message, with GPU-5.3-large",
		"Authorization: Bearer abc":            "Authorization: [hidden]",
		`{"access_token": "abcdefgh"}`:         `{"[hidden]"}`,
		"https://x.example/?key=abcdefg&b=1":   "https://x.example/?[hidden]&b=1",
		"sk-proj-aaaaaaaaaaaa was refused":     "[hidden] was refused",
		"eyJhbGciOiJI.eyJzdWIi.c2ln":           "[hidden]",
		"id 9f86d081884c7d659a2feaa0c55ad015x": "id [hidden]",
		"some-very-long-model-name-preview-05": "some-very-long-model-name-preview-05",
		"ada@example.com":                      "ada@example.com",
		"two\nlines":                           "two lines",
	} {
		assert.Equal(t, want, h.clean(text), text)
	}
}

func TestMask(t *testing.T) {
	t.Parallel()

	names := masks{}

	assert.Equal(t, "sk-abc…", names.mask("sk-abcdefghijklmnopqrstuvwxyz"))
	assert.Equal(t, "sk-abc… (2)", names.mask("sk-abcdefghijklmnopqrstuvwxy0"))
	assert.Equal(t, "…", names.mask("abc"))
	assert.Equal(t, "ho…", names.mask("home-key"))
}

func TestSearchItems(t *testing.T) {
	t.Parallel()

	result, _ := poll(t, newFake(t, map[string]answer{
		filesPath: files(`{"auth_index":"a&b","provider":"acme","email":"ada@example.com","status":"active","quota":{"signals":{"plan":"pro"}}}`),
		usagePath: {200, `{"usage":{"total_requests":1,"apis":{"unknown":{"total_requests":1,"models":{"big-1":{"total_requests":1}}}}}}`},
	}))
	connector := domain.Connector{ID: uuid.New(), Name: "Home"}
	page := "/cliproxy?connector=" + connector.ID.String()

	assert.Equal(t, []domain.SearchItem{
		{
			Kind: "account", Title: "ada@example.com", Subtitle: "acme, active · Home", URL: page + "&account=a%26b",
			Keywords: []string{"cliproxy", "acme", "pro"},
		},
		{Kind: "model", Title: "big-1", Subtitle: "1 request · Home", URL: page + "&model=big-1", Keywords: []string{"cliproxy"}},
	}, New(nil).SearchItems(result.Payload, connector))

	assert.Empty(t, New(nil).SearchItems(json.RawMessage(`{}`), connector))
	assert.Empty(t, New(nil).SearchItems(json.RawMessage(`[]`), connector))
}

func TestNamesOfModelsStay(t *testing.T) {
	t.Parallel()

	h := hider{}.with([]string{"home-key"})

	for _, name := range []string{"Vendor/Model3-235B-A22B", "model3-235b-a22b-2507", "Model3-235B-A22B-Instruct"} {
		assert.Equal(t, name, h.name(name))
	}

	assert.Equal(t, "[hidden]", h.name("home-key"))
	assert.Equal(t, "[hidden]", h.name("sk-0123456789abcdef"))
}

// A server of one's own often takes any key, and gets its own name for one.
func TestAKeyThatIsTheNameOfItsProvider(t *testing.T) {
	t.Parallel()

	_, found := poll(t, newFake(t, map[string]answer{
		filesPath:    files(),
		inFlightPath: {200, `{"in_flight":3,"by_provider":{"local":1,"other":2}}`},
		keysPath:     {200, `{"local":{"http://local:11434/v1|local":{"success":1}},"other":{"http://other:8000/v1|Other":{"success":2}}}`},
	}))

	assert.Equal(t, map[string]int64{"local": 1, "other": 2}, found.InFlight.ByProvider)
	assert.Equal(t, "other:8000", found.Usage.Keys[0].Host)
}

func TestNewerSignalsReplaceAnOldAnswer(t *testing.T) {
	t.Parallel()

	entry := func(at, used string) answer {
		return files(fmt.Sprintf(`{"auth_index":"a","provider":"acme","status":"active","supports_quota":true,
			"quota":{"observed_at":%q,"signals":{"Acme-5h-Utilization":%q}}}`, at, used))
	}

	f := newFake(t, map[string]answer{filesPath: entry("2026-01-15T11:59:00Z", "0.1")})
	f.quotas["a"] = answer{200, `{"groups":[{"buckets":[{"window":"5h","remainingFraction":0.6,"resetTime":"0001-01-01T00:00:00Z"}]}]}`}
	driver, clock := newDriver()

	_, found := pollWith(t, driver, f)
	assert.InDelta(t, 60, found.Quotas[0].RemainingPct, 0, "the year 1 is no time that is over")
	assert.Nil(t, found.Quotas[0].ResetsAt)

	f.mu.Lock()
	f.quotas["a"], f.answers[filesPath] = answer{502, `{}`}, entry("2026-01-15T12:50:00Z", "0.99")
	f.mu.Unlock()

	*clock = clock.Add(55 * time.Minute)
	result, found := pollWith(t, driver, f)
	assert.InDelta(t, 1, found.Quotas[0].RemainingPct, 0)
	assert.Equal(t, domain.StatusDegraded, result.Status)
}

func TestWhatIsLeftOutStillCounts(t *testing.T) {
	t.Parallel()

	var entries []string

	for i := range maxQuotas + 20 {
		used, status := "0.1", "active"
		if i >= maxQuotas+18 {
			used, status = "0.99", "error"
		}

		entries = append(entries, fmt.Sprintf(`{"auth_index":"%03d","provider":"acme","label":"account-%03d","status":%q,
			"quota":{"observed_at":"2026-01-15T11:59:00Z","signals":{"Acme-5h-Utilization":%q}}}`, i, i, status, used))
	}

	result, found := poll(t, newFake(t, map[string]answer{filesPath: files(entries...)}))

	assert.Len(t, found.Accounts, maxAccounts)
	assert.Len(t, found.Quotas, maxQuotas)
	assert.Contains(t, result.Reason, "2 accounts with an error: account-418, account-419")
	assert.Contains(t, result.Reason, "quota almost used up: account-418 5h (1% left)")
}

func TestWhatStrangersSee(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath: files(
			`{"id":"one.json","auth_index":"1","provider":"alpha","email":"ada@example.com","label":"ada@example.com","status":"active","supports_quota":true}`,
			`{"id":"two.json","auth_index":"2","provider":"alpha","email":"grace@example.com","label":"grace@example.com","status":"error","unavailable":true,"status_message":"token of grace revoked"}`),
		inFlightPath: {200, `{"in_flight":3,"by_provider":{"alpha":3}}`},
		keysPath:     {200, `{"alpha":{"https://upstream.example.com|sk-1234567890abcdef":{"success":1,"failed":0}}}`},
	})
	f.quotas["1"] = answer{200, `{"groups":[{"displayName":"Weekly","buckets":[
		{"window":"5h","remainingFraction":0.84,"resetTime":"2026-01-15T15:00:00Z"}]}]}`}

	result, _ := poll(t, f)
	view, raw := embedtest.Show(t, New(nil), "cliproxy_overview", domain.EmbedConfig{}, f.config(), result)

	require.NotNil(t, view.CLIProxy)
	assert.Equal(t, "degraded", view.Status)
	assert.EqualValues(t, 3, *view.CLIProxy.InFlight)
	assert.Equal(t, 1, *view.CLIProxy.AccountsHealthy)
	assert.Equal(t, 2, *view.CLIProxy.AccountsTotal)
	assert.InDelta(t, 84, *view.CLIProxy.QuotaRemainingPct, 0.1)
	require.Len(t, view.CLIProxy.Quotas, 1)
	assert.Equal(t, "alpha", view.CLIProxy.Quotas[0].Provider)
	assert.NotNil(t, view.CLIProxy.Quotas[0].ResetsAt)

	for _, private := range []string{"ada", "grace", "example.com", "one.json", "sk-1", "revoked", "8.1.39", "127.0.0.1", f.url} {
		assert.NotContains(t, raw, private)
	}
}
