package messages_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
)

func TestLoginCode(t *testing.T) {
	t.Parallel()

	mail, err := messages.LoginCode("ada@example.com", "042317", 10*time.Minute)
	require.NoError(t, err)

	assert.Equal(t, "ada@example.com", mail.To)
	assert.NotContains(t, mail.Subject, "042317", "subjects are logged and shown on locked screens")

	for _, body := range []string{mail.Text, mail.HTML} {
		assert.Contains(t, body, "042317")
		assert.Contains(t, body, "10 minutes")
	}
}

func TestTestMessageIsEscaped(t *testing.T) {
	t.Parallel()

	mail, err := messages.Test("ada@example.com", "https://ark.example.com/<b>")
	require.NoError(t, err)

	assert.Contains(t, mail.Text, "https://ark.example.com/<b>")
	assert.NotContains(t, mail.HTML, "<b>")
}

func TestUpdateAvailable(t *testing.T) {
	t.Parallel()

	mail, err := messages.UpdateAvailable("ada@example.com", "https://ark.example.com", "1.0.0", domain.Release{
		Version: "1.1.0", URL: "https://github.com/ada/ark/releases/tag/v1.1.0", Title: "<b>", Notes: "not in the mail",
	})
	require.NoError(t, err)
	assert.Equal(t, "The Ark 1.1.0 is available", mail.Subject)

	for _, body := range []string{mail.Text, mail.HTML} {
		assert.Contains(t, body, "1.1.0")
		assert.Contains(t, body, "1.0.0")
		assert.Contains(t, body, "https://github.com/ada/ark/releases/tag/v1.1.0")
		assert.Contains(t, body, "https://ark.example.com/settings?tab=updates")
		assert.NotContains(t, body, "not in the mail")
	}

	mail, err = messages.UpdateAvailable("ada@example.com", "https://ark.example.com", "1.0.0", domain.Release{Version: "1.1.0"})
	require.NoError(t, err)
	assert.NotContains(t, mail.HTML, `href=""`)
	assert.NotContains(t, mail.Text, "What is new")
}

func TestUpdateResult(t *testing.T) {
	t.Parallel()

	started := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)

	for state, subject := range map[domain.UpdateState]string{
		domain.UpdateSucceeded:  "The Ark was updated to 1.1.0",
		domain.UpdateRolledBack: "The update to 1.1.0 was rolled back",
		domain.UpdateFailed:     "The update to 1.1.0 failed",
	} {
		mail, err := messages.UpdateResult("ada@example.com", "https://ark.example.com", "1.0.1", domain.UpdateJob{
			State: state, TargetVersion: "1.1.0", PreviousVersion: "1.0.0", StartedAt: started, Message: "said <so>",
		})
		require.NoError(t, err)
		assert.Equal(t, subject, mail.Subject)
		assert.Contains(t, mail.Text, "said <so>")
		assert.NotContains(t, mail.HTML, "<so>")

		for _, body := range []string{mail.Text, mail.HTML} {
			for _, part := range []string{subject, "1.0.0", "1.0.1", "2026-05-06 07:08:09 UTC", "unknown", "/settings?tab=updates"} {
				assert.Contains(t, body, part)
			}
		}
	}
}
