package messages_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
)

var began = time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)

func offline(event domain.AlertEvent) domain.AlertItem {
	return domain.AlertItem{
		IncidentID: uuid.New(), Event: event, Severity: domain.SeverityCritical, Title: "pve-2 is offline",
		Place: "Proxmox · Home", Detail: "no answer <in> 10 s", StartedAt: began,
	}
}

func TestAlertThatFires(t *testing.T) {
	t.Parallel()

	mail, err := messages.Alert("ada@example.com", "[The Ark]", domain.AlertMessage{
		Event: domain.AlertFire, Title: "pve-2 is offline", Text: "all of it as text",
		Items: []domain.AlertItem{offline(domain.AlertFire)}, URL: "https://ark.example.com/alerts?a=1&b=2", At: began.Add(125 * time.Minute),
	})
	require.NoError(t, err)

	assert.Equal(t, "ada@example.com", mail.To)
	assert.Equal(t, "[The Ark] pve-2 is offline", mail.Subject)
	assert.Equal(t, `pve-2 is offline

This is what The Ark noticed.

[Critical] pve-2 is offline
Where: Proxmox · Home
Since: 2026-05-06 07:08:09 UTC
So far: 2 h 5 min
no answer <in> 10 s

Open: https://ark.example.com/alerts?a=1&b=2
`, mail.Text)

	for _, part := range []string{
		"Critical", "pve-2 is offline", "Proxmox · Home", "no answer &lt;in&gt; 10 s", "2026-05-06 07:08:09 UTC", "2 h 5 min",
		`href="https://ark.example.com/alerts?a=1&amp;b=2"`,
	} {
		assert.Contains(t, mail.HTML, part)
	}

	assert.NotContains(t, mail.HTML, "<in>")
}

func TestAlertsOfEveryKind(t *testing.T) {
	t.Parallel()

	ended := began.Add(3*24*time.Hour + 4*time.Hour)
	over := offline(domain.AlertResolve)
	over.ResolvedAt = &ended

	signIn := domain.AlertItem{Event: domain.AlertFire, Severity: domain.SeverityWarning, Title: "Someone signed in", StartedAt: began, Instant: true}

	for name, test := range map[string]struct {
		event  domain.AlertEvent
		items  []domain.AlertItem
		want   []string
		absent []string
	}{
		"over": {
			domain.AlertResolve, []domain.AlertItem{over},
			[]string{"This is over.", "Critical, over", "2026-05-09 11:08:09 UTC", "3 d 4 h"}, []string{"So far"},
		},
		"several over": {domain.AlertResolve, []domain.AlertItem{over, over}, []string{"These are over."}, nil},
		"goes on": {
			domain.AlertRenotify, []domain.AlertItem{offline(domain.AlertRenotify)},
			[]string{"This still goes on.", "So far", "3 d 5 h"}, []string{"Until", "over"},
		},
		"several go on": {
			domain.AlertRenotify, []domain.AlertItem{offline(domain.AlertRenotify), signIn}, []string{"These still go on."}, nil,
		},
		"in the morning": {
			domain.AlertDigest, []domain.AlertItem{over, signIn},
			[]string{"held back during quiet hours", "Critical, over", "Lasted", "Someone signed in", "Warning", "When"}, []string{"So far"},
		},
		"something that happened": {domain.AlertFire, []domain.AlertItem{signIn}, []string{"When"}, []string{"Since", "So far", "Where"}},
		"a test":                  {domain.AlertTest, nil, []string{"This is a test.", "the text"}, []string{"Since"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mail, err := messages.Alert("ada@example.com", "", domain.AlertMessage{
				Event: test.event, Title: "the title", Text: "the text", Items: test.items, At: began.Add(3*24*time.Hour + 5*time.Hour),
			})
			require.NoError(t, err)
			assert.Equal(t, "the title", mail.Subject)
			assert.NotContains(t, mail.HTML, "href", "there is nowhere to go")
			assert.NotContains(t, mail.Text, "Open:")

			for _, body := range []string{mail.Text, mail.HTML} {
				for _, part := range test.want {
					assert.Contains(t, body, part)
				}

				for _, part := range test.absent {
					assert.NotContains(t, body, part)
				}
			}
		})
	}
}

func TestLengthsOfAlerts(t *testing.T) {
	t.Parallel()

	for lasted, want := range map[time.Duration]string{
		-time.Minute: "0 s", 40 * time.Second: "40 s", 90 * time.Second: "1 min", time.Hour: "1 h",
		25 * time.Hour: "1 d 1 h", 48*time.Hour + time.Minute: "2 d",
	} {
		mail, err := messages.Alert("ada@example.com", "", domain.AlertMessage{
			Event: domain.AlertFire, Items: []domain.AlertItem{offline(domain.AlertFire)}, At: began.Add(lasted),
		})
		require.NoError(t, err)
		assert.Contains(t, mail.Text, "So far: "+want+"\n")
	}

	mail, err := messages.Alert("ada@example.com", "", domain.AlertMessage{Items: []domain.AlertItem{offline(domain.AlertFire)}})
	require.NoError(t, err)
	assert.NotContains(t, mail.Text, "So far", "without a time there is no telling")
}

// A line break in a subject could begin another header, and one in a title another incident.
func TestAlertTitlesStayOnOneShortLine(t *testing.T) {
	t.Parallel()

	item := offline(domain.AlertFire)
	item.Title = "a\n[Critical] b"

	mail, err := messages.Alert("ada@example.com", "[The Ark]", domain.AlertMessage{
		Title: "a\r\nBcc: grace@example.com " + strings.Repeat("ü", 1000), Items: []domain.AlertItem{item}, URL: "javascript:alert(1)",
	})
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(mail.Subject, "[The Ark] a Bcc: grace@example.com ü"), mail.Subject)
	assert.True(t, utf8.ValidString(mail.Subject))
	assert.LessOrEqual(t, utf8.RuneCountInString(mail.Subject), 150)
	assert.Contains(t, mail.Text, "[Critical] a [Critical] b\n")
	assert.NotContains(t, mail.HTML, "javascript:")
}
