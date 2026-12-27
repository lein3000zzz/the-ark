package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/updates"
)

const updatesPath = basePath + "/updates"

var updatesTag = []string{"Updates"}

// ReleaseBody is the latest release.
type ReleaseBody struct {
	Version     string    `json:"version" example:"1.2.3"`
	Tag         string    `json:"tag" example:"v1.2.3"`
	Title       string    `json:"title"`
	Notes       string    `json:"notes" doc:"What is new, in Markdown"`
	HTMLURL     string    `json:"html_url" doc:"Its page on GitHub, or empty"`
	PublishedAt time.Time `json:"published_at"`
}

// UpdateJobBody is the latest update.
type UpdateJobBody struct {
	Status          string     `json:"status" enum:"idle,running,succeeded,rolled_back,failed" doc:"idle before the first one"`
	TargetVersion   string     `json:"target_version"`
	PreviousVersion string     `json:"previous_version" doc:"What ran when it was started"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	Message         string     `json:"message" doc:"How it is going, or how it went"`
	LogTail         string     `json:"log_tail" doc:"The end of what the updater did"`
}

// UpdateNoticesBody says what the admin gets mail about.
type UpdateNoticesBody struct {
	EmailNotifyAvailable bool `json:"email_notify_available" doc:"Mail about each new release, once"`
	EmailNotifyResult    bool `json:"email_notify_result" doc:"Mail when an update is finished, was rolled back or failed"`
}

// UpdateNoticesRequest changes what it names and leaves the rest.
type UpdateNoticesRequest struct {
	EmailNotifyAvailable *bool `json:"email_notify_available,omitempty"`
	EmailNotifyResult    *bool `json:"email_notify_result,omitempty"`
}

// UpdateReport is everything there is to know about updates.
type UpdateReport struct {
	CurrentVersion  string       `json:"current_version" example:"1.2.2"`
	Latest          *ReleaseBody `json:"latest,omitempty" doc:"Missing while no release is known"`
	UpdateAvailable bool         `json:"update_available" doc:"Whether the latest release is newer than what runs. Never for a build that is not a release"`
	LastCheckedAt   *time.Time   `json:"last_checked_at,omitempty"`
	CheckError      string       `json:"check_error,omitempty" doc:"Why the last check failed"`

	UpdaterConfigured bool   `json:"updater_configured" doc:"Whether an update can be started from here"`
	UpdaterReachable  bool   `json:"updater_reachable"`
	UpdaterError      string `json:"updater_error,omitempty" doc:"Why the updater does not answer"`

	Job           UpdateJobBody     `json:"job"`
	Notifications UpdateNoticesBody `json:"notifications"`
}

type (
	updateReportOutput  struct{ Body UpdateReport }
	updateJobOutput     struct{ Body UpdateJobBody }
	updateNoticesOutput struct{ Body UpdateNoticesBody }
)

// ApplyUpdateRequest names the release to install.
type ApplyUpdateRequest struct {
	Version string `json:"version" minLength:"5" maxLength:"64" pattern:"^[0-9]+\\.[0-9]+\\.[0-9]+$" patternDescription:"a version such as 1.2.3" example:"1.2.3" doc:"The latest release, which has to be newer than what runs"`
}

func (h *handlers) registerUpdates() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-update-status",
		Method:      http.MethodGet,
		Path:        updatesPath + "/status",
		Summary:     "What runs, what is the latest release, and how the last update went",
		Description: "Says what is known already. It does not ask GitHub.",
		Tags:        updatesTag,
	}), h.updateStatus)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "check-for-updates",
		Method:      http.MethodPost,
		Path:        updatesPath + "/check",
		Summary:     "Look for a new release now",
		Description: "Answers 200 whether or not GitHub did, and says why it did not in check_error.",
		Tags:        updatesTag,
		Errors:      []int{http.StatusTooManyRequests},
	}), h.checkForUpdates)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "apply-update",
		Method:      http.MethodPost,
		Path:        updatesPath + "/apply",
		Summary:     "Install the latest release",
		Description: "Answers once the updater has begun. It restarts the API too, and goes back to the version before if the new one does not work. " +
			"Answers 409 while an update runs or when there is no updater, and 424 when the updater does not answer.",
		Tags:          updatesTag,
		DefaultStatus: http.StatusAccepted,
		Errors:        []int{http.StatusConflict, http.StatusUnprocessableEntity, http.StatusFailedDependency},
	}), h.applyUpdate)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-update-settings",
		Method:      http.MethodPatch,
		Path:        updatesPath + "/settings",
		Summary:     "Change what there is mail about",
		Tags:        updatesTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.saveUpdateNotices)
}

func (h *handlers) updateStatus(ctx context.Context, _ *struct{}) (*updateReportOutput, error) {
	status, err := h.Updates.Status(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &updateReportOutput{Body: updateReport(status)}, nil
}

func (h *handlers) checkForUpdates(ctx context.Context, _ *struct{}) (*updateReportOutput, error) {
	status, err := h.Updates.CheckNow(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &updateReportOutput{Body: updateReport(status)}, nil
}

func (h *handlers) applyUpdate(ctx context.Context, in *struct{ Body ApplyUpdateRequest }) (*updateJobOutput, error) {
	job, err := h.Updates.Apply(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.Version)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &updateJobOutput{Body: updateJobBody(job)}, nil
}

func (h *handlers) saveUpdateNotices(
	ctx context.Context, in *struct{ Body UpdateNoticesRequest },
) (*updateNoticesOutput, error) {
	saved, err := h.Updates.SaveNotices(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, updates.NoticesPatch{
		Available: in.Body.EmailNotifyAvailable, Result: in.Body.EmailNotifyResult,
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &updateNoticesOutput{Body: updateNoticesBody(saved)}, nil
}

func updateReport(s updates.Status) UpdateReport {
	report := UpdateReport{
		CurrentVersion:    s.Current,
		UpdateAvailable:   s.Available,
		LastCheckedAt:     timeOrNil(s.CheckedAt),
		CheckError:        s.CheckError,
		UpdaterConfigured: s.Configured,
		UpdaterReachable:  s.Reachable,
		UpdaterError:      s.UpdaterError,
		Job:               updateJobBody(s.Job),
		Notifications:     updateNoticesBody(s.Notices),
	}

	if s.Latest != nil {
		report.Latest = &ReleaseBody{
			Version: s.Latest.Version, Tag: s.Latest.Tag, Title: s.Latest.Title, Notes: s.Latest.Notes,
			HTMLURL: s.Latest.URL, PublishedAt: s.Latest.PublishedAt,
		}
	}

	return report
}

func updateJobBody(job domain.UpdateJob) UpdateJobBody {
	return UpdateJobBody{
		Status:          string(job.State),
		TargetVersion:   job.TargetVersion,
		PreviousVersion: job.PreviousVersion,
		StartedAt:       timeOrNil(job.StartedAt),
		FinishedAt:      timeOrNil(job.FinishedAt),
		Message:         job.Message,
		LogTail:         job.LogTail,
	}
}

func updateNoticesBody(n domain.UpdateNotices) UpdateNoticesBody {
	return UpdateNoticesBody{EmailNotifyAvailable: n.Available, EmailNotifyResult: n.Result}
}

func timeOrNil(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}

	return &at
}
