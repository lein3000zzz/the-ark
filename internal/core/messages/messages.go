// Package messages writes the mails The Ark sends, each as plain text and as HTML.
package messages

import (
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

//go:embed templates
var files embed.FS

var (
	textTemplates = texttemplate.Must(texttemplate.ParseFS(files, "templates/*.txt"))
	htmlTemplates = htmltemplate.Must(htmltemplate.ParseFS(files, "templates/*.html"))
)

// LoginCode is the mail with the code that completes a sign-in. The subject leaves the code
// out: subjects are logged, and shown on locked screens.
func LoginCode(to, code string, validFor time.Duration) (ports.Mail, error) {
	return render(to, "Your sign-in code for The Ark", "login_code", map[string]any{
		"Code":    code,
		"Minutes": int(validFor.Minutes()),
	})
}

// Test is the mail that shows that the mail settings work.
func Test(to, publicURL string) (ports.Mail, error) {
	return render(to, "Test message from The Ark", "test", map[string]any{"PublicURL": publicURL})
}

// updatesPath is the page about updates.
const updatesPath = "/settings?tab=updates"

// UpdateAvailable is the mail about a new release.
func UpdateAvailable(to, publicURL, current string, release domain.Release) (ports.Mail, error) {
	return render(to, "The Ark "+release.Version+" is available", "update_available", map[string]any{
		"Version":     release.Version,
		"Current":     current,
		"URL":         release.URL,
		"SettingsURL": publicURL + updatesPath,
	})
}

// UpdateResult is the mail about how an update went. running is the version that sends it.
func UpdateResult(to, publicURL, running string, job domain.UpdateJob) (ports.Mail, error) {
	var title, explanation string

	switch job.State {
	case domain.UpdateSucceeded:
		title = "The Ark was updated to " + job.TargetVersion
		explanation = "The new version is running and well."
	case domain.UpdateRolledBack:
		title = "The update to " + job.TargetVersion + " was rolled back"
		explanation = "The new version did not work, so the one before is running again."
	case domain.UpdateFailed, domain.UpdateIdle, domain.UpdateRunning:
		title = "The update to " + job.TargetVersion + " failed"
		explanation = "Look at the details, and at the containers if something does not work."
	}

	return render(to, title, "update_result", map[string]any{
		"Title":       title,
		"Explanation": explanation,
		"Version":     job.TargetVersion,
		"Previous":    job.PreviousVersion,
		"Running":     running,
		"Started":     moment(job.StartedAt),
		"Finished":    moment(job.FinishedAt),
		"Message":     job.Message,
		"SettingsURL": publicURL + updatesPath,
	})
}

func moment(at time.Time) string {
	if at.IsZero() {
		return "unknown"
	}

	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

func render(to, subject, name string, data map[string]any) (ports.Mail, error) {
	data["Subject"] = subject

	var text, html strings.Builder

	if err := textTemplates.ExecuteTemplate(&text, name+".txt", data); err != nil {
		return ports.Mail{}, fmt.Errorf("write mail: %w", err)
	}

	if err := htmlTemplates.ExecuteTemplate(&html, name+".html", data); err != nil {
		return ports.Mail{}, fmt.Errorf("write mail: %w", err)
	}

	return ports.Mail{To: to, Subject: subject, Text: text.String(), HTML: html.String()}, nil
}
