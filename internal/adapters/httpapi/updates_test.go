package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// releases is a source of releases that has none until a test says so.
type releases struct {
	latest *domain.Release
	err    error
	asked  int
}

func (r *releases) Latest(context.Context) (domain.Release, error) {
	r.asked++

	switch {
	case r.err != nil:
		return domain.Release{}, r.err
	case r.latest == nil:
		return domain.Release{}, domain.ErrNoRelease
	default:
		return *r.latest, nil
	}
}

// sidecar is an updater that is not there until a test says so.
type sidecar struct {
	there bool
	err   error
	job   domain.UpdateJob
	asked []string
}

func (s *sidecar) Configured() bool { return s.there }

func (s *sidecar) Status(context.Context) (domain.UpdateJob, error) {
	if !s.there {
		return domain.UpdateJob{}, domain.ErrNoUpdater
	}

	return s.job, s.err
}

func (s *sidecar) Apply(_ context.Context, version string) (domain.UpdateJob, error) {
	s.asked = append(s.asked, version)

	if s.err != nil {
		return domain.UpdateJob{}, s.err
	}

	s.job = domain.UpdateJob{
		State: domain.UpdateRunning, TargetVersion: version, StartedAt: time.Now().UTC(), Message: "Starting the update",
	}

	return s.job, nil
}

// withRelease is an app that runs 1.2.3 while 1.3.0 is out, and somebody who is signed in.
func withRelease(t *testing.T) (*app, *browser) {
	t.Helper()

	a := localApp(t)
	a.updater.there, a.updater.job = true, domain.UpdateJob{State: domain.UpdateIdle}
	a.releases.latest = &domain.Release{
		Version: "1.3.0", Tag: "v1.3.0", Title: "The Ark 1.3.0", Notes: "* things", URL: "https://github.com/ada/ark/releases/tag/v1.3.0",
		PublishedAt: time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC),
	}

	b := a.public()
	b.setUp(t)

	return a, b
}

func TestUpdateStatus(t *testing.T) {
	t.Parallel()

	a, b := withRelease(t)
	a.updater.there = false

	idle := object{"status": "idle", "target_version": "", "previous_version": "", "message": "", "log_tail": ""}
	notifications := object{"email_notify_available": true, "email_notify_result": true}

	response := b.do(http.MethodGet, "/updates/status", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, object{
		"current_version": "1.2.3", "update_available": false, "updater_configured": false, "updater_reachable": false,
		"job": idle, "notifications": notifications,
	}, decode(t, response))
	assert.Zero(t, a.releases.asked)

	report := decode(t, b.do(http.MethodPost, "/updates/check", nil))
	assert.NotEmpty(t, report["last_checked_at"])
	delete(report, "last_checked_at")
	assert.Equal(t, object{
		"current_version": "1.2.3", "update_available": true, "updater_configured": false, "updater_reachable": false,
		"latest": object{
			"version": "1.3.0", "tag": "v1.3.0", "title": "The Ark 1.3.0", "notes": "* things",
			"html_url": "https://github.com/ada/ark/releases/tag/v1.3.0", "published_at": "2026-05-06T07:08:09Z",
		},
		"job": idle, "notifications": notifications,
	}, report)

	response = b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"})
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, decode(t, response)["detail"], "ARK_UPDATER_TOKEN")

	a.releases.err = errors.New("GitHub is away")
	report = decode(t, b.do(http.MethodPost, "/updates/check", nil))
	assert.Equal(t, "GitHub is away", report["check_error"])
	assert.Equal(t, true, report["update_available"])
}

func TestChecksForUpdatesAreLimited(t *testing.T) {
	t.Parallel()

	a, b := withRelease(t)

	for range 5 {
		require.Equal(t, http.StatusOK, b.do(http.MethodPost, "/updates/check", nil).Code)
	}

	response := b.do(http.MethodPost, "/updates/check", nil)
	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.Regexp(t, `^[1-9]\d*$`, response.Header().Get("Retry-After"))
	assert.Equal(t, 5, a.releases.asked)
	assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/updates/status", nil).Code)
}

func TestApplyUpdate(t *testing.T) {
	t.Parallel()

	a, b := withRelease(t)

	response := b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"})
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code, "nobody has looked for releases yet")

	require.Equal(t, http.StatusOK, b.do(http.MethodPost, "/updates/check", nil).Code)

	for _, version := range []any{
		"", "latest", "v1.3.0", "1.3.0-rc.1", "1.3.0 --pull always", "1.3.0\nARK_SECRET_KEY=x", "$(reboot)", "1.2.3", "9.9.9",
		"01.3.0", 1.3, nil, strings.Repeat("1", 100) + ".0.0",
	} {
		response := b.do(http.MethodPost, "/updates/apply", object{"version": version})
		assert.Equal(t, http.StatusUnprocessableEntity, response.Code, "%v", version)
	}

	response = b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"}, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://evil.example")
	})
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Equal(t, http.StatusUnauthorized, a.public().do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"}).Code)
	assert.Empty(t, a.updater.asked)

	a.updater.err = fmt.Errorf("%w: it does not answer", domain.ErrUpdaterFailed)
	response = b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"})
	assert.Equal(t, http.StatusFailedDependency, response.Code)
	assert.Contains(t, decode(t, response)["detail"], "does not answer")

	report := decode(t, b.do(http.MethodGet, "/updates/status", nil))
	assert.Equal(t, false, report["updater_reachable"])
	assert.Contains(t, report["updater_error"], "does not answer")

	a.updater.err = nil
	response = b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"})
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	assert.Equal(t, "running", decode(t, response)["status"])
	assert.Equal(t, "1.2.3", decode(t, response)["previous_version"])

	a.updater.err = domain.ErrUpdating
	response = b.do(http.MethodPost, "/updates/apply", object{"version": "1.3.0"})
	assert.Equal(t, http.StatusConflict, response.Code)

	entries := decode(t, b.do(http.MethodGet, "/audit?limit=3", nil))["entries"].([]any)
	results := []any{}

	for _, entry := range entries {
		assert.Equal(t, "system.update.start", entry.(object)["action"])
		assert.Equal(t, testEmail, entry.(object)["actor_email"])
		assert.Equal(t, "1.3.0", entry.(object)["target_id"])
		results = append(results, entry.(object)["metadata"].(object)["result"])
	}

	assert.Equal(t, []any{"refused", "accepted", "refused"}, results)
}

func TestUpdateSettings(t *testing.T) {
	t.Parallel()

	_, b := withRelease(t)

	response := b.do(http.MethodPatch, "/updates/settings", object{"email_notify_available": false})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	saved := object{"email_notify_available": false, "email_notify_result": true}
	assert.Equal(t, saved, decode(t, response))
	assert.Equal(t, saved, decode(t, b.do(http.MethodGet, "/updates/status", nil))["notifications"])

	entry := decode(t, b.do(http.MethodGet, "/audit?limit=1", nil))["entries"].([]any)[0].(object)
	assert.Equal(t, "settings.updates.updated", entry["action"])
	assert.Equal(t, saved, entry["metadata"])

	response = b.do(http.MethodPatch, "/updates/settings", object{"auto_apply": true})
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
}
