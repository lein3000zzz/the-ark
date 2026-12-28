package cliproxy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	logsPath      = "/v8/management/observability/logs"
	oldLogsPath   = "/v0/management/logs"
	errorsPath    = "/v8/management/observability/logs/errors"
	oldErrorsPath = "/v0/management/request-error-logs"
)

func ptr[T any](value T) *T { return &value }

func manage(t *testing.T, driver *Driver, f *fake, command domain.ProxyCommand) (domain.ProxyOutcome, error) {
	t.Helper()

	outcome, err := driver.Manage(t.Context(), f.config(), json.RawMessage(keySecret), command)

	text := outcome.Account + outcome.Message
	if err != nil {
		text += err.Error()
	}

	assert.NotContains(t, text, "hunter2")

	return outcome, err
}

func TestManagementHasToBeTurnedOn(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	allowed := func(raw string) bool { return driver.ManagementAllowed(json.RawMessage(raw)) }

	assert.False(t, allowed(`{"base_url":"https://proxy.example.com"}`), "as configs from before it are")
	assert.False(t, allowed(`{"base_url":"https://proxy.example.com","allow_management_actions":false}`))
	assert.False(t, allowed(`{"allow_management_actions":true}`))
	assert.True(t, allowed(`{"base_url":"https://proxy.example.com","allow_management_actions":true}`))

	assert.Equal(t, driver.Endpoint(json.RawMessage(`{"base_url":"https://proxy.example.com"}`)),
		driver.Endpoint(json.RawMessage(`{"base_url":"https://proxy.example.com","allow_management_actions":true}`)),
		"the saved key stays")
}

func TestActions(t *testing.T) {
	t.Parallel()

	const done = `{"status":"ok"}`

	list := files(`{"auth_index":"a1","id":"id-a","name":"ada.json","provider":"acme","email":"ada@example.com","status":"active"}`,
		`{"id":"id-b","name":"bob.json","provider":"acme","label":"Bob","status":"active"}`)

	for name, test := range map[string]struct {
		command domain.ProxyCommand
		answers map[string]answer
		sent    []string
		want    domain.ProxyOutcome
	}{
		"cooldown": {
			domain.ProxyCommand{Action: domain.ProxyResetCooldown, AuthIndex: "a1"},
			map[string]answer{"POST /v8/management/routing/cooldown/reset": {200, done}},
			[]string{`POST /v8/management/routing/cooldown/reset {"auth_index":"a1"}`},
			domain.ProxyOutcome{Account: "ada@example.com"},
		},
		"cooldown on an older version": {
			domain.ProxyCommand{Action: domain.ProxyResetCooldown, AuthIndex: "a1"},
			map[string]answer{"POST /v0/management/reset-quota": {200, done}},
			[]string{`POST /v8/management/routing/cooldown/reset {"auth_index":"a1"}`, `POST /v0/management/reset-quota {"auth_index":"a1"}`},
			domain.ProxyOutcome{Account: "ada@example.com"},
		},
		"quota": {
			domain.ProxyCommand{Action: domain.ProxyResetQuota, AuthIndex: "a1", PluginID: "quota.one"},
			map[string]answer{"POST /v0/management/quota/reset": {200, `{"status":"ok","message":"Reset, with token=hunter2hunter2"}`}},
			[]string{`POST /v0/management/quota/reset {"auth_index":"a1","plugin_id":"quota.one"}`},
			domain.ProxyOutcome{Account: "ada@example.com", Message: "Reset, with [hidden]"},
		},
		"status": {
			domain.ProxyCommand{Action: domain.ProxySetCredentialStatus, AuthIndex: "a1", Disabled: ptr(true)},
			map[string]answer{"PATCH /v8/management/credentials/status": {200, done}},
			[]string{`PATCH /v8/management/credentials/status {"auth_index":"a1","disabled":true,"name":"ada.json"}`},
			domain.ProxyOutcome{Account: "ada@example.com"},
		},
		"status by name": {
			domain.ProxyCommand{Action: domain.ProxySetCredentialStatus, Name: "bob.json", Disabled: ptr(false)},
			map[string]answer{"PATCH /v0/management/auth-files/status": {200, done}},
			[]string{
				`PATCH /v8/management/credentials/status {"disabled":false,"name":"bob.json"}`,
				`PATCH /v0/management/auth-files/status {"disabled":false,"name":"bob.json"}`,
			},
			domain.ProxyOutcome{Account: "Bob"},
		},
		"verify": {
			domain.ProxyCommand{Action: domain.ProxyVerifyCredential, AuthIndex: "a1"},
			map[string]answer{"POST /v8/management/credentials/verify": {200, `{"status":"ok","verified":true}`}},
			[]string{`POST /v8/management/credentials/verify {"auth_index":"a1","name":"ada.json"}`},
			domain.ProxyOutcome{Account: "ada@example.com", Message: "A request went through this account."},
		},
		"refresh credentials": {
			domain.ProxyCommand{Action: domain.ProxyRefreshCredentials},
			map[string]answer{"POST /v8/management/credentials/refresh": {200, `{"ok":true,"results":[
				{"id":"id-a","success":true},{"id":"id-b","success":false,"error":"Bearer hunter2 expired"}]}`}},
			[]string{`POST /v8/management/credentials/refresh {"all":true}`},
			domain.ProxyOutcome{Message: "Renewed 1 of 2 tokens. It did not work for Bob: [hidden] expired"},
		},
		"refresh models": {
			domain.ProxyCommand{Action: domain.ProxyRefreshModels},
			map[string]answer{"POST /v8/management/models/refresh": {200, `{"ok":true}`}},
			[]string{`POST /v8/management/models/refresh`},
			domain.ProxyOutcome{},
		},
		"refresh models on an older version": {
			domain.ProxyCommand{Action: domain.ProxyRefreshModels},
			nil,
			[]string{`POST /v8/management/models/refresh`},
			domain.ProxyOutcome{Message: "This version of the proxy cannot load its catalogs again. What its accounts serve is read anew."},
		},
		"switch": {
			domain.ProxyCommand{Action: domain.ProxySetSwitch, Switch: domain.ProxySwitchProject, Value: ptr(false)},
			map[string]answer{"PUT /v0/management/quota-exceeded/switch-project": {200, done}},
			[]string{`PUT /v0/management/quota-exceeded/switch-project {"value":false}`},
			domain.ProxyOutcome{},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			answers := map[string]answer{filesPath: list}
			for path, given := range test.answers {
				answers[path] = given
			}

			f := newFake(t, answers)
			driver, _ := newDriver()
			outcome, err := manage(t, driver, f, test.command)
			require.NoError(t, err)
			assert.Equal(t, test.want, outcome)
			assert.Equal(t, test.sent, f.sent)
		})
	}
}

func TestEverySwitchHasItsPlace(t *testing.T) {
	t.Parallel()

	for _, name := range domain.ProxySwitches() {
		path := switchPlaces[name].older
		require.NotEmpty(t, path, name)
		assert.Equal(t, strings.ReplaceAll(string(name), "_", "-"), path[strings.LastIndex(path, "/")+1:])

		f := newFake(t, map[string]answer{filesPath: files(), "PUT " + path: {200, `{}`}})
		driver, _ := newDriver()
		_, err := manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxySetSwitch, Switch: name, Value: ptr(true)})
		require.NoError(t, err)
		assert.Equal(t, []string{"PUT " + path + ` {"value":true}`}, f.sent)
	}
}

func TestActionsThatFail(t *testing.T) {
	t.Parallel()

	list := files(`{"auth_index":"a1","name":"ada.json","provider":"acme","label":"Ada","status":"active"}`)
	reset := domain.ProxyCommand{Action: domain.ProxyResetQuota, AuthIndex: "a1"}
	verify := domain.ProxyCommand{Action: domain.ProxyVerifyCredential, AuthIndex: "a1"}

	for name, test := range map[string]struct {
		command domain.ProxyCommand
		path    string
		answer  answer
		want    string
	}{
		"refused": {
			reset, "POST /v0/management/quota/reset", answer{502, `{"error":"plugin quota reset failed: Bearer hunter2 is over"}`},
			"answered 502 plugin quota reset failed: [hidden] is over",
		},
		"no way to do it": {
			reset, "POST /v0/management/quota/reset", answer{501, `{"error":"no quota provider available for credential to reset"}`},
			"nobody can reset the quota of this account: its provider has no way to do that",
		},
		"too old": {verify, "POST /nowhere", answer{}, "this version of the proxy cannot do that"},
		"gone meanwhile": {
			verify, "POST /v8/management/credentials/verify", answer{404, `{"error":"auth file not found"}`}, "answered 404 auth file not found",
		},
		"not confirmed": {
			verify, "POST /v8/management/credentials/verify", answer{200, `{"verified":false}`}, "the proxy could not confirm that this account works",
		},
		"nothing renewed": {
			domain.ProxyCommand{Action: domain.ProxyRefreshCredentials}, "POST /v8/management/credentials/refresh",
			answer{200, `{"ok":true,"results":[{"id":"x","success":false,"error":"offline"}]}`}, "no token could be renewed: offline",
		},
	} {
		f := newFake(t, map[string]answer{filesPath: list, test.path: test.answer})
		driver, _ := newDriver()
		_, err := manage(t, driver, f, test.command)
		require.EqualError(t, err, test.want, name)
	}

	// A provider that refuses an account says nothing about the management key.
	f := newFake(t, map[string]answer{filesPath: list, "POST /v8/management/credentials/verify": {401, `{"error":"unauthorized"}`}})
	driver, _ := newDriver()
	outcome, err := manage(t, driver, f, verify)
	require.EqualError(t, err, "answered 401 unauthorized")
	assert.Equal(t, "Ada", outcome.Account)
	_, _ = pollWith(t, driver, f)

	for _, command := range []domain.ProxyCommand{
		{Action: domain.ProxyResetCooldown, AuthIndex: "a2"},
		{Action: domain.ProxyVerifyCredential, Name: "bob.json"},
		{Action: domain.ProxyVerifyCredential, Name: "bob.json", AuthIndex: "a1"},
		{Action: domain.ProxyRefreshQuota, AuthIndex: "a1"},
	} {
		f := newFake(t, map[string]answer{filesPath: list})
		driver, _ := newDriver()
		_, err := manage(t, driver, f, command)

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid, "%v", command)
		assert.Empty(t, f.sent)
	}
}

// The driver checks a command by itself too, and never sends one that could lead elsewhere.
func TestCommandsThatMakeNoSense(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{filesPath: files(`{"auth_index":"a1","name":"../x.json","status":"active"}`)})
	driver, _ := newDriver()

	for _, command := range []domain.ProxyCommand{
		{}, {Action: "delete_credential", AuthIndex: "a1"},
		{Action: domain.ProxyResetCooldown}, {Action: domain.ProxyResetCooldown, Name: "a.json"},
		{Action: domain.ProxyResetCooldown, AuthIndex: "../a1"}, {Action: domain.ProxyResetCooldown, AuthIndex: "a1\n"},
		{Action: domain.ProxyResetCooldown, AuthIndex: strings.Repeat("a", 129)},
		{Action: domain.ProxyResetCooldown, AuthIndex: "a1", PluginID: "one"},
		{Action: domain.ProxyResetQuota, AuthIndex: "a1", PluginID: "../one"},
		{Action: domain.ProxyResetQuota, AuthIndex: "a1", PluginID: "a..b"}, {Action: domain.ProxyResetQuota, AuthIndex: "a1", PluginID: "a/b"},
		{Action: domain.ProxySetCredentialStatus, AuthIndex: "a1"}, {Action: domain.ProxySetCredentialStatus, Disabled: ptr(true)},
		{Action: domain.ProxyVerifyCredential, Name: "../x.json"}, {Action: domain.ProxyVerifyCredential, Name: "/etc/passwd"},
		{Action: domain.ProxyVerifyCredential, Name: `..\x.json`}, {Action: domain.ProxyVerifyCredential, Name: "a\x00.json"},
		{Action: domain.ProxyVerifyCredential, Name: " a.json"}, {Action: domain.ProxyVerifyCredential},
		{Action: domain.ProxyVerifyCredential, AuthIndex: "a1", Disabled: ptr(true)},
		{Action: domain.ProxySetSwitch, Value: ptr(true)}, {Action: domain.ProxySetSwitch, Switch: "api-keys", Value: ptr(true)},
		{Action: domain.ProxySetSwitch, Switch: "../config", Value: ptr(true)}, {Action: domain.ProxySetSwitch, Switch: domain.ProxyDebug},
		{Action: domain.ProxyRefreshModels, AuthIndex: "a1"}, {Action: domain.ProxyRefreshCredentials, Value: ptr(true)},
		{Action: domain.ProxyRefreshQuota, Name: "a.json"},
	} {
		_, err := manage(t, driver, f, command)

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid, "%+v", command)
	}

	assert.Zero(t, f.count(filesPath), "not even the accounts were read")
}

func TestQuotasCanBeAskedForAnew(t *testing.T) {
	t.Parallel()

	quota := func(left float64) answer {
		return answer{200, fmt.Sprintf(`{"groups":[{"buckets":[{"window":"5h","remainingFraction":%g}]}]}`, left)}
	}

	entries := []string{`{"auth_index":"none","provider":"acme","label":"None","status":"active"}`}
	quotas := map[string]answer{}

	for i := range 12 {
		index := fmt.Sprintf("a%02d", i)
		entries = append(entries, fmt.Sprintf(`{"auth_index":%q,"provider":"acme","label":%q,"status":"active","supports_quota":true}`, index, index))
		quotas[index] = quota(0.5)
	}

	f := newFake(t, map[string]answer{filesPath: files(entries...), "POST /v0/management/quota/reset": {200, `{}`}})
	f.quotas = quotas
	driver, _ := newDriver()

	_, _ = pollWith(t, driver, f)
	_, found := pollWith(t, driver, f)
	require.Len(t, found.Quotas, 12)
	assert.Equal(t, 12, f.count(quotaPath))

	f.mu.Lock()
	f.quotas["a03"], f.quotas["a04"] = quota(0.9), answer{502, `{"error":"no luck"}`}
	f.mu.Unlock()

	outcome, err := manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyRefreshQuota, AuthIndex: "a03"})
	require.NoError(t, err)
	assert.Equal(t, domain.ProxyOutcome{Account: "a03", Message: "Asked about 1 account."}, outcome)
	assert.Equal(t, 13, f.count(quotaPath), "though the last answer is new")

	_, found = pollWith(t, driver, f)
	assert.Equal(t, 13, f.count(quotaPath))
	assert.InDelta(t, 90, found.Quotas[3].RemainingPct, 0)

	outcome, err = manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyRefreshQuota})
	require.NoError(t, err)
	assert.Equal(t, "Asked about 11 accounts. There was no answer about a04.", outcome.Message)
	assert.Equal(t, 25, f.count(quotaPath), "all of them, and not as many as one poll would")

	_, err = manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyRefreshQuota, AuthIndex: "a04"})
	require.EqualError(t, err, "no answer about a04: answered 502 no luck")

	_, found = pollWith(t, driver, f)
	require.Len(t, found.Quotas, 12, "what was known of it stays")
	assert.Equal(t, 27, f.count(quotaPath), "and is asked for again, as someone wants to know")

	_, err = manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyResetQuota, AuthIndex: "a05"})
	require.NoError(t, err)

	_, _ = pollWith(t, driver, f)
	assert.Equal(t, 29, f.count(quotaPath), "after a reset, the old answer is of no use")

	outcome, err = manage(t, driver, newFake(t, map[string]answer{filesPath: files()}), domain.ProxyCommand{Action: domain.ProxyRefreshQuota})
	require.NoError(t, err)
	assert.Contains(t, outcome.Message, "no account")
}

// Models are read again after what changes who serves them.
func TestModelsAreReadAgain(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath:  files(`{"auth_index":"a1","name":"a.json","provider":"acme","status":"active"}`),
		modelsPath: served("one"), "POST /v8/management/models/refresh": {200, `{}`}, "PATCH /v8/management/credentials/status": {200, `{}`},
	})
	driver, _ := newDriver()

	for i, command := range []domain.ProxyCommand{
		{Action: domain.ProxyRefreshModels}, {Action: domain.ProxySetCredentialStatus, AuthIndex: "a1", Disabled: ptr(false)},
	} {
		_, _ = pollWith(t, driver, f)
		_, _ = pollWith(t, driver, f)
		assert.Equal(t, i+1, f.count(modelsPath))

		_, err := manage(t, driver, f, command)
		require.NoError(t, err)
	}
}

// Actions count as tries of a wrong key too, five of which shut the address out.
func TestActionsWithAWrongKey(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{filesPath: files()})
	driver, _ := newDriver()
	wrong := json.RawMessage(`{"management_key":"wrong-hunter2"}`)

	for range 3 {
		_, err := driver.Manage(t.Context(), f.config(), wrong, domain.ProxyCommand{Action: domain.ProxyRefreshQuota})
		require.ErrorContains(t, err, "the management key was not accepted")
		_, err = driver.Logs(t.Context(), f.config(), wrong, domain.ProxyLogQuery{Limit: 1})
		require.Error(t, err)
		_, err = driver.ErrorLogs(t.Context(), f.config(), wrong)
		require.Error(t, err)
		_, err = driver.ErrorLog(t.Context(), f.config(), wrong, "error-a.log")
		require.Error(t, err)
		_, err = driver.Poll(t.Context(), f.config(), wrong)
		require.Error(t, err)
	}

	assert.Equal(t, 1, f.wrong)
}

func readLogs(t *testing.T, f *fake, query domain.ProxyLogQuery) (domain.ProxyLogs, error) {
	t.Helper()

	driver, _ := newDriver()
	logs, err := driver.Logs(t.Context(), f.config(), json.RawMessage(keySecret), query)
	assert.NotContains(t, strings.Join(logs.Lines, "\n"), "hunter2")

	return logs, err
}

func TestLogs(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{
		filesPath: files(),
		keysPath:  {200, `{"acme":{"https://api.acme.example/v1|plain hunter2 words":{"success":1}}}`},
		logsPath + "?limit=200": {200, `{"lines":["[2026-01-15 12:00:00] [info ] GET /v1/models 200","Authorization: Bearer hunter2",
			"used plain hunter2 words","and mgmt-hunter2"],"line-count":4,"latest-timestamp":1,"next-cursor":"eyJ2IjoxfQ"}`},
		logsPath + "?cursor=eyJ2IjoxfQ&limit=2": {200, `{"lines":["a","b","c"],"next-cursor":"not a cursor","cursor-reset":true}`},
	})

	logs, err := readLogs(t, f, domain.ProxyLogQuery{Limit: 200})
	require.NoError(t, err)
	assert.Equal(t, domain.ProxyLogs{
		Enabled: true, NextCursor: "eyJ2IjoxfQ",
		Lines: []string{"[2026-01-15 12:00:00] [info ] GET /v1/models 200", "Authorization: [hidden]", "used [hidden]", "and [hidden]"},
	}, logs)

	logs, err = readLogs(t, f, domain.ProxyLogQuery{Limit: 2, Cursor: "eyJ2IjoxfQ"})
	require.NoError(t, err)
	assert.Equal(t, domain.ProxyLogs{Enabled: true, Lines: []string{"b", "c"}, Reset: true}, logs)

	for _, query := range []domain.ProxyLogQuery{{}, {Limit: 1001}, {Limit: 1, Cursor: "a&limit=5"}, {Limit: 1, Cursor: strings.Repeat("a", 2049)}} {
		_, err := readLogs(t, f, query)

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid)
	}

	off := answer{400, `{"error":"logging to file disabled"}`}
	logs, err = readLogs(t, newFake(t, map[string]answer{filesPath: files(), logsPath: off}), domain.ProxyLogQuery{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, domain.ProxyLogs{Lines: []string{}}, logs)

	// The log is of the most use when something is wrong with the rest.
	logs, err = readLogs(t, newFake(t, map[string]answer{filesPath: {500, `{}`}, oldLogsPath: {200, `{"lines":["x"]}`}}), domain.ProxyLogQuery{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, logs.Lines)

	_, err = readLogs(t, newFake(t, map[string]answer{filesPath: files(), logsPath: {500, `{"error":"token=hunter2hunter2"}`}}), domain.ProxyLogQuery{Limit: 1})
	require.EqualError(t, err, "answered 500 [hidden]")

	_, err = readLogs(t, newFake(t, map[string]answer{filesPath: files()}), domain.ProxyLogQuery{Limit: 1})
	require.EqualError(t, err, errTooOld.Error())
}

func TestErrorLogs(t *testing.T) {
	t.Parallel()

	const name = "error-v1-messages-2026-01-15T120000-1a2b3c4d.log"

	long := "begin\n" + strings.Repeat("0123456789 0123456789\n", 20_000) + "end\n"
	f := newFake(t, map[string]answer{
		filesPath: files(),
		errorsPath: {200, `{"files":[{"name":"` + name + `","size":12,"modified":1768478400},{"name":"error-..%2f.log"},
			{"name":"../main.log"},{"name":"main.log"},{"name":"error-a/../../b.log"}]}`},
		errorsPath + "/" + name:           {200, "=== REQUEST INFO ===\r\nAuthorization: Bearer hunter2\n\tBody: {\"api_key\":\"hunter2\"}\n"},
		errorsPath + "/error-long.log":    {200, long},
		oldErrorsPath + "/error-old.log":  {200, "old"},
		errorsPath + "/error-missing.log": {404, `{"error":"log file not found"}`},
	})
	driver, _ := newDriver()
	secret := json.RawMessage(keySecret)

	list, err := driver.ErrorLogs(t.Context(), f.config(), secret)
	require.NoError(t, err)
	assert.Equal(t, []domain.ProxyErrorLog{{Name: name, Size: 12, ModifiedAt: time.Unix(1768478400, 0).UTC()}}, list)

	file, err := driver.ErrorLog(t.Context(), f.config(), secret, name)
	require.NoError(t, err)
	assert.Equal(t, domain.ProxyErrorText{
		Name: name, Text: "=== REQUEST INFO ===\nAuthorization: [hidden]\n\tBody: {\"api_key\":\"[hidden]\"}\n",
	}, file)

	file, err = driver.ErrorLog(t.Context(), f.config(), secret, "error-long.log")
	require.NoError(t, err)
	assert.True(t, file.Truncated)
	assert.LessOrEqual(t, len(file.Text), domain.MaxProxyLogText)
	assert.Greater(t, len(file.Text), domain.MaxProxyLogText*9/10)
	assert.True(t, strings.HasPrefix(file.Text, "begin\n") && strings.HasSuffix(file.Text, "\nend\n"))
	assert.Contains(t, file.Text, "789\n[… the middle was left out …]\n0123")
	assert.Greater(t, strings.Index(file.Text, "left out"), domain.MaxProxyLogText/5, "the end is most of it, but not all")

	file, err = driver.ErrorLog(t.Context(), f.config(), secret, "error-old.log")
	require.NoError(t, err)
	assert.Equal(t, "old", file.Text)

	_, err = driver.ErrorLog(t.Context(), f.config(), secret, "error-missing.log")
	require.EqualError(t, err, "answered 404 log file not found")

	before := f.count(filesPath)

	for _, bad := range []string{
		"", "main.log", "error-.log", "error-a.txt", "../error-a.log", "error-../../config.log", "error-a/b.log", `error-a\b.log`, "error-%2e%2e.log",
		"error-a..b.log", "error-a.log\n", "error-a.log?x=.log", "error-a\x00.log", "error-" + strings.Repeat("a", 300) + ".log",
	} {
		_, err := driver.ErrorLog(t.Context(), f.config(), secret, bad)

		var invalid *domain.InvalidError

		require.ErrorAs(t, err, &invalid, bad)
	}

	assert.Equal(t, before, f.count(filesPath))
}

func fileOf(h hider, text string) string {
	shown, _ := h.file(text, domain.MaxProxyLogText)

	return shown
}

func TestCredentialsInLogs(t *testing.T) {
	t.Parallel()

	h := hider{}.with([]string{"home-key"})

	for text, want := range map[string]string{
		"X-Api-Key: a b c":                                "X-Api-Key: [hidden]",
		"  Cookie: session=abc; other=def":                "  Cookie: [hidden]",
		"Proxy-Authorization: Basic YTpi":                 "Proxy-Authorization: [hidden]",
		`"Authorization": "Bearer abc",`:                  `"Authorization": "[hidden]",`,
		`{"access_token":"ab","expires":5}`:               `{"access_token":"[hidden]","expires":5}`,
		`{"password":"a \"quoted, b","user":"ada"}`:       `{"password":"[hidden]","user":"ada"}`,
		`body "{\"refresh_token\":\"a b\",\"x\":1}"`:      `body "{\"refresh_token\":\"[hidden]\",\"x\":1}"`,
		"client_secret=abc&grant_type=code":               "client_secret=[hidden]&grant_type=code",
		"map[Authorization:[Bearer abc] Accept:[*/*]]":    "map[Authorization:[[hidden]] Accept:[*/*]]",
		"GET /v1/models?key=abc&alt=sse":                  "GET /v1/models?key=[hidden]&alt=sse",
		"GET /callback?state=ab&code=cd":                  "GET /callback?state=[hidden]&code=[hidden]",
		"via socks5://ada:pass@10.0.0.1:1080":             "via socks5://[hidden]@10.0.0.1:1080",
		"with home-key":                                   "with [hidden]",
		"sent sk-abcdefgh12345":                           "sent [hidden]",
		"jwt eyJhbGciOiJI.eyJzdWIi.c2ln here":             "jwt [hidden] here",
		"random 9f86d081884c7d659a2feaa0c55ad015x":        "random [hidden]",
		`{"max_tokens":4096,"input_tokens": 12}`:          `{"max_tokens":4096,"input_tokens": 12}`,
		"[2026-01-15 12:00:00] [1a2b3c4d] 200 | 1.2s | x": "[2026-01-15 12:00:00] [1a2b3c4d] 200 | 1.2s | x",
		"a\x1b[31mred\x1b[0m\tline":                       "a [31mred [0m line",
	} {
		assert.Equal(t, want, h.line(text), text)
	}

	private := "key:\n-----BEGIN RSA PRIVATE KEY-----\nabc\ndef\n-----END RSA PRIVATE KEY-----\nafter\n-----BEGIN PRIVATE KEY-----\nabc"
	assert.Equal(t, "key:\n[hidden]\nafter\n[hidden]", fileOf(h, private))
	assert.Equal(t, strings.Repeat("é ", maxLogLine/3)+"…", h.line(strings.Repeat("é ", maxLogLine)))
	assert.Equal(t, "a\nX-Token: [hidden]\nb: c", fileOf(h, "a\r\nX-Token: d e f\r\nb: c"))
}

// Requests have files and commands in them, which have credentials in every notation there is.
func TestCredentialsWithinRequests(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		`{"secret_key":"hunter2hunter2"}`, `{"secretKey":"hunter2hunter2"}`, `SECRET_KEY=hunter2-prod`, `{"passphrase":"hunter2hunter2"}`,
		`{"api_keys":["hunter2-client-key"]}`, `AWS_SECRET_ACCESS_KEY=hunter2`, `{"SecretAccessKey":"hunter2"}`, `SSH_KEY="hunter2"`,
		"map[Cookie:[theme=dark; session=hunter2] Accept:[*/*]]", "[2026-01-15 12:00:00] [debug] Cookie: theme=dark; session=hunter2",
		`{"content":"curl -H 'Cookie: theme=dark; session=hunter2' https://x.example"}`,
		`curl -H 'Authorization: ApiKey hunter2'`, `map[Authorization:[ApiKey hunter2]]`, `x token: Basic hunter2`,
		`{"content":"DB_PASSWORD=\"correct horse hunter2\"\nA=1"}`, `{"content":"DB_PASSWORD='correct horse hunter2'\nA=1"}`,
		`{"content":"DB_PASSWORD=a,hunter2pw\nA=1"}`, `{"content":"password = \"hunter2\""}`,
		`{"arguments":"{\"password\":\"a \\\"quoted hunter2\"}"}`, `{\\\"password\\\":\\\"a hunter2\\\"}`,
		`{"Set-Cookie":["theme=dark; Path=/","session=hunter2; Path=/"]}`, `{"password":["a","hunter2"]}`,
		`{\"passwords\":1,\"password\":[\"a\",\"hunter2\"]}`, "\"password\": [\n  \"a\",\n  \"hunter2\"\n]",
		"via socks5://ada:p@hunter2@10.0.0.1:1", "api-keys:\n  - hunter2\n  - \"b hunter2\"\nport: 1",
		`{"content":"api-keys:\n  - hunter2\n  - \"b hunter2\"\nport: 1"}`, "remote-management:\n  secret-key: hunter2 words",
		"mysql --password hunter2 -h db", "mysql --password=hunter2 -h db", `{"token":"never closed hunter2`, `password => 'hunter2'`,
		`{"access_token":"a\/hunter2"}`, `access_token=a\/hunter2 b`,
	} {
		assert.NotContains(t, fileOf(nil, text), "hunter2", text)
		assert.NotContains(t, fileOf(nil, "before\n  "+text+"\nafter"), "hunter2", text)
		assert.NotContains(t, hider{}.line(text), "hunter2", text)
	}

	for _, text := range []string{
		`{"model":"big-1","max_tokens":4096,"usage":{"input_tokens":12}}`, "[2026-01-15 12:00:00] [info] 200 | 1.2s | 10.0.0.1 | POST \"/v1/messages\"",
		`{"role":"user","content":"what is a token, and which secret is it?"}`, `{"token":null,"password":false}`, "a\nb: c\n",
	} {
		assert.Equal(t, text, fileOf(nil, text), "there is nothing to hide")
	}

	assert.Equal(t, "api-keys:\n  - [hidden]\n  - [hidden]\nport: 1", fileOf(nil, "api-keys:\n  - ab\n  - \"c d\"\nport: 1"))
	assert.Equal(t, `body {"a":"X=\"[hidden]\" SECRET=\"[hidden]\"\nB=2"}`, fileOf(hider{"xyz"}, `body {"a":"X=\"xyz\" SECRET=\"b c\"\nB=2"}`))
}

// Wherever a file is cut, there is no part of a credential left.
func TestCutsDoNotSplitACredential(t *testing.T) {
	t.Parallel()

	const most = 2_000

	entry := `{\"db_password\":\"hunter2 pass abcdefghijklmnopqrstuvwxyz\",\"n\":1}`

	for shift := range len(entry) + 1 {
		// All of it in one line, and with the cuts at every place of an entry sooner or later.
		text := strings.Repeat("x", shift) + strings.Repeat(entry, 40) + strings.Repeat("y", shift)
		shown, shortened := hider{}.file(text, most)
		require.True(t, shortened)
		require.LessOrEqual(t, len(shown), most)
		require.False(t, strings.Contains(shown, "hunter2") || strings.Contains(shown, "pass abc") || strings.Contains(shown, "wxyz"), shift)
	}

	shown := hider{}.line(strings.Repeat("a", maxLogLine-9) + ` token="hunter2 hunter2 hunter2"`)
	assert.NotContains(t, shown, "hunter2")

	// What stands for a credential is longer than this one, so that not all of the file fits.
	shown, shortened := hider{}.file("FIRST LINE\n"+strings.Repeat("token=abc\n", most/10-2)+"LAST LINE", most)
	assert.True(t, shortened)
	assert.LessOrEqual(t, len(shown), most)
	assert.True(t, strings.HasPrefix(shown, "FIRST LINE\n") && strings.HasSuffix(shown, "LAST LINE"))
	assert.Contains(t, shown, "left out")
}

// The older addresses are going away. Without them, everything has to be found at the newer ones.
func TestWithoutTheOlderAddresses(t *testing.T) {
	t.Parallel()

	const (
		logs  = "/v8/management/config/observability/logs/"
		quota = pluginsPath + "/one/quota"
	)

	f := newFake(t, map[string]answer{
		"/v8/management/credentials": files(
			`{"auth_index":"a1","name":"a.json","provider":"acme","label":"Ada","status":"active","supports_quota":true,"quota_plugin_id":"one"}`),
		quota: {200, `{"groups":[{"buckets":[{"window":"5h","remainingFraction":0.5}]}]}`}, "DELETE " + quota: {200, `{"message":"done"}`},
		"/v8/management/observability/usage/api-keys":                        {200, `{"acme":{"https://api.acme.example/v1|sk-hunter2-key":{"success":5}}}`},
		"/v8/management/config/oauth/excluded-models":                        {200, `{"acme":["old-*"]}`},
		"/v8/management/config/observability/usage/usage-statistics-enabled": {200, `true`},
		logs + "logging-to-file":                                             {200, `false`},
		logs + "debug":                                                       {404, `{"error":"not_found"}`},
		"PUT " + logs + "debug":                                              {200, `{"ok":true}`},
	})
	driver, _ := newDriver()

	tested, err := driver.Test(t.Context(), f.config(), json.RawMessage(keySecret))
	require.NoError(t, err)
	assert.Equal(t, "CLIProxyAPI 8.1.39, which accepts the key, with usage statistics on", tested.Message)

	_, found := pollWith(t, driver, f)
	assert.Empty(t, found.Notes)
	require.Len(t, found.Accounts, 1)
	assert.Equal(t, []string{"old-*"}, found.Accounts[0].ExcludedModels)
	require.Len(t, found.Quotas, 1)
	assert.Equal(t, "one", found.Quotas[0].Plugin)
	assert.Len(t, found.Usage.Keys, 1)
	assert.True(t, *found.Switches[domain.ProxyUsageStatistics])
	assert.False(t, *found.Switches[domain.ProxyLoggingToFile])
	assert.False(t, *found.Switches[domain.ProxyDebug], "what is not in the config is off")
	assert.Nil(t, found.Switches[domain.ProxyRequestLog])

	_, err = manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxySetSwitch, Switch: domain.ProxyDebug, Value: ptr(true)})
	require.NoError(t, err)
	assert.Equal(t, "PUT "+logs+"debug true", f.sent[len(f.sent)-1])

	outcome, err := manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyResetQuota, AuthIndex: "a1"})
	require.NoError(t, err)
	assert.Equal(t, "done", outcome.Message)
	assert.Equal(t, "DELETE "+quota+"?auth_index=a1", f.sent[len(f.sent)-1])
	assert.Zero(t, f.wrong)
}

func TestAnUnreadableListIsNoEmptyOne(t *testing.T) {
	t.Parallel()

	f := newFake(t, map[string]answer{filesPath: {502, `{}`}})
	driver, _ := newDriver()
	_, err := manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyRefreshQuota})
	require.ErrorContains(t, err, "the accounts cannot be read: answered 502")

	f = newFake(t, map[string]answer{
		filesPath:   files(`{"auth_index":"a","provider":"acme","status":"active","supports_quota":true}`),
		pluginsPath: {500, `{"error":"plugin_discovery_failed"}`},
	})
	_, err = manage(t, driver, f, domain.ProxyCommand{Action: domain.ProxyRefreshQuota})
	require.ErrorContains(t, err, "the plugins cannot be read")
}

// The answer of a plugin is an old one after a reset too, even if nobody can say which plugin it was.
func TestAResetMakesAnswersOfPluginsOld(t *testing.T) {
	t.Parallel()

	left := func(share string) answer {
		return answer{200, `{"groups":[{"buckets":[{"window":"5h","remainingFraction":` + share + `}]}]}`}
	}
	set := func(f *fake, change func()) {
		f.mu.Lock()
		defer f.mu.Unlock()

		change()
	}

	f := newFake(t, map[string]answer{
		filesPath:                         files(`{"auth_index":"a","provider":"acme","label":"A","status":"active","supports_quota":true}`),
		pluginsPath:                       {200, `{"plugins":[{"id":"one","effective_enabled":true,"supports_quota":true,"quota_provider":"acme"}]}`},
		"POST /v0/management/quota/reset": {200, `{}`},
	})
	f.quotas["a one"] = left("0")
	driver, clock := newDriver()
	reset := domain.ProxyCommand{Action: domain.ProxyResetQuota, AuthIndex: "a"}

	_, found := pollWith(t, driver, f)
	assert.InDelta(t, 0, found.Quotas[0].RemainingPct, 0)

	_, err := manage(t, driver, f, reset)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(pluginsPath), "it takes no question to know what is old")

	// The provider needs a moment.
	set(f, func() { f.quotas["a one"] = answer{502, `{}`} })
	_, found = pollWith(t, driver, f)
	assert.InDelta(t, 0, found.Quotas[0].RemainingPct, 0)

	*clock = clock.Add(4 * time.Second)

	set(f, func() { f.quotas["a one"] = left("1") })
	_, found = pollWith(t, driver, f)
	assert.InDelta(t, 100, found.Quotas[0].RemainingPct, 0, "one failure does not bring the old answer back for minutes")

	// But not with every poll for good.
	_, err = manage(t, driver, f, reset)
	require.NoError(t, err)
	set(f, func() { f.quotas["a one"] = answer{502, `{}`} })
	*clock = clock.Add(quotaRetries)
	_, _ = pollWith(t, driver, f)
	asked := f.count(quotaPath)
	*clock = clock.Add(time.Second)
	_, _ = pollWith(t, driver, f)
	assert.Equal(t, asked, f.count(quotaPath))
}

// A poll may have asked before an action and get its answer after it.
func TestAnswersThatCrossAnAction(t *testing.T) {
	t.Parallel()

	quotas, models := newQuotaCache(), newModelCache()
	of := quotaKey{source: quotaSource{index: "a", plugin: "one"}}
	round := quotas.round()

	quotas.expire(of.proxy, now, map[string]bool{"a": true})
	quotas.put(of, round, fetchedQuota{at: now, tried: now})
	assert.False(t, quotas.get(of).due.IsZero(), "it is asked for again")
	quotas.put(of, quotas.round(), fetchedQuota{at: now, tried: now})
	assert.True(t, quotas.get(of).due.IsZero())

	about := modelKey{name: "a.json"}
	round = models.round()
	models.drop(about.proxy)
	models.put(about, round, fetchedModels{at: now, tried: now})
	assert.True(t, models.get(about).tried.IsZero())
	models.put(about, models.round(), fetchedModels{at: now, tried: now})
	assert.False(t, models.get(about).tried.IsZero())
}
