// Package storetest is the tests every ports.Store has to pass.
package storetest

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const contenders = 12

// Run tests the stores that open returns, a new and empty one each time.
func Run(t *testing.T, open func(t *testing.T) ports.Store) {
	t.Helper()

	tests := map[string]func(*testing.T, ports.Store){
		"users":          testUsers,
		"transactions":   testTransactions,
		"sessions":       testSessions,
		"challenges":     testChallenges,
		"attempts race":  testAttemptsRace,
		"devices":        testDevices,
		"recovery codes": testRecoveryCodes,
		"recovery race":  testRecoveryRace,
		"audit":          testAudit,
		"settings":       testSettings,
		"purge":          testPurge,
		"bookmarks":      testBookmarks,
		"connectors":     testConnectors,
		"widgets":        testWidgets,
		"embeds":         testEmbeds,
		"snapshots":      testSnapshots,
		"rollups":        testRollups,
		"rollup race":    testRollupRace,
		"retention":      testRetention,

		"probe assertions":    testProbeAssertions,
		"snapshot pages":      testSnapshotPages,
		"uptime":              testUptime,
		"uptime race":         testUptimeRace,
		"alert channels":      testAlertChannels,
		"alert rules":         testAlertRules,
		"alert states":        testAlertStates,
		"alert incidents":     testAlertIncidents,
		"alert incident list": testAlertIncidentList,
		"alert refs":          testAlertRefs,
		"alert refs race":     testAlertRefsRace,
		"alert deliveries":    testAlertDeliveries,
		"alert mutes":         testAlertMutes,
		"alert link tokens":   testAlertLinkTokens,
		"alert link race":     testAlertLinkRace,
		"alert lock race":     testAlertLockRace,
		"alert cascades":      testAlertCascades,
		"alert retention":     testAlertRetention,
		"alert transactions":  testAlertTransactions,
		"alert copies":        testAlertCopies,
		"installed plugins":   testInstalledPlugins,
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, open(t))
		})
	}
}

// now is whole microseconds, which is what the database keeps.
func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

func addUser(t *testing.T, store ports.Store, email string) domain.User {
	t.Helper()

	user, err := store.CreateUser(t.Context(), domain.User{
		ID: uuid.New(), Email: email, DisplayName: "Ada", PasswordHash: "hash", Role: domain.RoleAdmin,
		Security: domain.DefaultSecurity(),
	})
	require.NoError(t, err)

	return user
}

func testUsers(t *testing.T, store ports.Store) {
	ctx := t.Context()

	exists, err := store.HasUsers(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	user := addUser(t, store, "ada@example.com")
	assert.False(t, user.CreatedAt.IsZero())
	assert.Equal(t, domain.DefaultSecurity(), user.Security)

	exists, err = store.HasUsers(ctx)
	require.NoError(t, err)
	assert.True(t, exists)

	_, err = store.CreateUser(ctx, domain.User{ID: uuid.New(), Email: user.Email})
	require.Error(t, err, "one account for each address")

	byEmail, err := store.UserByEmail(ctx, user.Email)
	require.NoError(t, err)
	assert.Equal(t, user.ID, byEmail.ID)

	_, err = store.UserByEmail(ctx, "grace@example.com")
	require.ErrorIs(t, err, domain.ErrNotFound)

	_, err = store.CreateUser(ctx, domain.User{
		ID: uuid.New(), Email: "guest@example.com", Role: "guest", Security: domain.DefaultSecurity(),
	})
	require.NoError(t, err)

	second := addUser(t, store, "grace.hopper@example.com")
	admins, err := store.Admins(ctx)
	require.NoError(t, err)
	assert.Equal(t, []domain.User{user, second}, admins)

	security := domain.SecuritySettings{TailnetFastPathEnabled: true, TrustedDeviceDays: 7}
	require.NoError(t, store.UpdatePassword(ctx, user.ID, "other"))
	require.NoError(t, store.UpdateSecurity(ctx, user.ID, security))

	changed, err := store.User(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, "other", changed.PasswordHash)
	assert.Equal(t, security, changed.Security)

	require.ErrorIs(t, store.UpdatePassword(ctx, uuid.New(), "x"), domain.ErrNotFound)
	require.ErrorIs(t, store.UpdateSecurity(ctx, uuid.New(), security), domain.ErrNotFound)
	_, err = store.User(ctx, uuid.New())
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testTransactions(t *testing.T, store ports.Store) {
	ctx := t.Context()
	stop := errors.New("stop")

	err := store.InTx(ctx, func(tx ports.Store) error {
		addUser(t, tx, "ada@example.com")

		return stop
	})
	require.ErrorIs(t, err, stop)

	exists, err := store.HasUsers(ctx)
	require.NoError(t, err)
	assert.False(t, exists, "nothing is kept of a transaction that failed")

	// Looking for what is not there does not spoil the rest of the transaction.
	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		_, err := tx.LockUser(ctx, uuid.New())
		assert.ErrorIs(t, err, domain.ErrNotFound)

		return tx.InTx(ctx, func(nested ports.Store) error {
			addUser(t, nested, "ada@example.com")

			return nil
		})
	}))

	exists, err = store.HasUsers(ctx)
	require.NoError(t, err)
	assert.True(t, exists)
}

func testSessions(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	ada, grace := addUser(t, store, "ada@example.com"), addUser(t, store, "grace@example.com")

	add := func(user domain.User, token string, expires time.Duration, seen time.Duration) uuid.UUID {
		id := uuid.New()
		require.NoError(t, store.CreateSession(ctx, domain.Session{
			ID: id, UserID: user.ID, TokenHash: []byte(token), UserAgent: "curl", IP: "192.0.2.1",
			ExpiresAt: at.Add(expires), LastSeenAt: at.Add(-seen),
		}))

		return id
	}

	first, second := add(ada, "first", time.Hour, time.Minute), add(ada, "second", time.Hour, time.Second)
	add(ada, "expired", 0, 0)
	other := add(grace, "other", time.Hour, 0)

	session, user, err := store.SessionByToken(ctx, []byte("first"), at)
	require.NoError(t, err)
	assert.Equal(t, first, session.ID)
	assert.Equal(t, ada.ID, user.ID)
	assert.Equal(t, "hash", user.PasswordHash)

	for _, token := range []string{"expired", "unknown"} {
		_, _, err = store.SessionByToken(ctx, []byte(token), at)
		require.ErrorIs(t, err, domain.ErrNotFound, token)
	}

	listed, err := store.Sessions(ctx, ada.ID, at)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, second, listed[0].ID, "the last used first")

	require.NoError(t, store.TouchSession(ctx, first, at, "100.64.0.7", true))

	listed, err = store.Sessions(ctx, ada.ID, at)
	require.NoError(t, err)
	assert.Equal(t, first, listed[0].ID)
	assert.Equal(t, "100.64.0.7", listed[0].IP)
	assert.True(t, listed[0].ViaTailnet)

	require.ErrorIs(t, store.DeleteSession(ctx, ada.ID, other), domain.ErrNotFound, "someone else's")
	require.NoError(t, store.DeleteSession(ctx, ada.ID, second))
	require.ErrorIs(t, store.DeleteSession(ctx, ada.ID, second), domain.ErrNotFound)

	add(ada, "third", time.Hour, 0)

	_, err = store.DeleteOtherSessions(ctx, ada.ID, first)
	require.NoError(t, err)

	listed, err = store.Sessions(ctx, ada.ID, at)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, first, listed[0].ID)

	revoked, err := store.DeleteOtherSessions(ctx, ada.ID, uuid.Nil)
	require.NoError(t, err)
	assert.EqualValues(t, 1, revoked)

	_, _, err = store.SessionByToken(ctx, []byte("other"), at)
	require.NoError(t, err, "someone else's stays")
}

func addChallenge(t *testing.T, store ports.Store, user uuid.UUID, token string, at time.Time) domain.Challenge {
	t.Helper()

	challenge := domain.Challenge{
		ID: uuid.New(), UserID: user, TokenHash: []byte(token), CodeHash: []byte("code"),
		MaxAttempts: 3, ExpiresAt: at.Add(time.Minute), CreatedAt: at,
	}
	require.NoError(t, store.CreateChallenge(t.Context(), challenge))

	return challenge
}

func testChallenges(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	user := addUser(t, store, "ada@example.com")

	challenge := addChallenge(t, store, user.ID, "token", at)

	found, err := store.Challenge(ctx, challenge.TokenHash, at)
	require.NoError(t, err)
	assert.Equal(t, challenge.ID, found.ID)
	assert.Zero(t, found.Attempts)

	_, err = store.Challenge(ctx, challenge.TokenHash, at.Add(time.Minute))
	require.ErrorIs(t, err, domain.ErrNotFound, "expired")

	require.NoError(t, store.ReplaceCode(ctx, challenge.ID, []byte("new"), at.Add(time.Hour), at))
	require.ErrorIs(t, store.UseChallenge(ctx, challenge.ID, []byte("code"), at), domain.ErrNotFound, "replaced")
	require.NoError(t, store.UseChallenge(ctx, challenge.ID, []byte("new"), at))
	require.ErrorIs(t, store.UseChallenge(ctx, challenge.ID, []byte("new"), at), domain.ErrNotFound, "once only")

	_, err = store.CountAttempt(ctx, challenge.TokenHash, at)
	require.ErrorIs(t, err, domain.ErrNotFound, "used")
	require.ErrorIs(t, store.ReplaceCode(ctx, challenge.ID, []byte("x"), at.Add(time.Hour), at), domain.ErrNotFound)

	another := addChallenge(t, store, user.ID, "another", at)
	require.NoError(t, store.DeleteChallenges(ctx, user.ID))

	_, err = store.Challenge(ctx, another.TokenHash, at)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

// race calls try from many goroutines at once and returns how many succeeded. The others
// must fail with domain.ErrNotFound.
func race(t *testing.T, try func() error) int {
	t.Helper()

	var (
		group sync.WaitGroup
		won   atomic.Int32
	)

	for range contenders {
		group.Go(func() {
			if err := try(); err == nil {
				won.Add(1)
			} else {
				assert.ErrorIs(t, err, domain.ErrNotFound)
			}
		})
	}

	group.Wait()

	return int(won.Load())
}

func testAttemptsRace(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	user := addUser(t, store, "ada@example.com")
	challenge := addChallenge(t, store, user.ID, "token", at)

	won := race(t, func() error {
		_, err := store.CountAttempt(ctx, challenge.TokenHash, at)

		return err
	})
	assert.Equal(t, challenge.MaxAttempts, won, "guesses at the same time get no more attempts")
	require.ErrorIs(t, store.ReplaceCode(ctx, challenge.ID, []byte("x"), at.Add(time.Hour), at), domain.ErrNotFound)
}

func testDevices(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	ada, grace := addUser(t, store, "ada@example.com"), addUser(t, store, "grace@example.com")

	device := domain.TrustedDevice{
		ID: uuid.New(), UserID: ada.ID, TokenHash: []byte("token"), Label: "Firefox on Linux", IP: "192.0.2.1",
		ExpiresAt: at.Add(time.Hour), LastUsedAt: at.Add(-time.Hour),
	}
	require.NoError(t, store.CreateDevice(ctx, device))

	used, err := store.UseDevice(ctx, ada.ID, device.TokenHash, "192.0.2.2", at)
	require.NoError(t, err)
	assert.Equal(t, device.ID, used.ID)
	assert.True(t, used.LastUsedAt.Equal(at))
	assert.Equal(t, "192.0.2.2", used.IP)

	_, err = store.UseDevice(ctx, grace.ID, device.TokenHash, "", at)
	require.ErrorIs(t, err, domain.ErrNotFound, "someone else's")
	_, err = store.UseDevice(ctx, ada.ID, device.TokenHash, "", at.Add(time.Hour))
	require.ErrorIs(t, err, domain.ErrNotFound, "expired")

	listed, err := store.Devices(ctx, ada.ID, at)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, device.Label, listed[0].Label)

	require.ErrorIs(t, store.DeleteDevice(ctx, grace.ID, device.ID), domain.ErrNotFound)
	require.NoError(t, store.DeleteDevice(ctx, ada.ID, device.ID))

	_, err = store.UseDevice(ctx, ada.ID, device.TokenHash, "", at)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testRecoveryCodes(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	ada, grace := addUser(t, store, "ada@example.com"), addUser(t, store, "grace@example.com")

	require.NoError(t, store.ReplaceRecoveryCodes(ctx, ada.ID, [][]byte{[]byte("a"), []byte("b")}))
	require.NoError(t, store.ReplaceRecoveryCodes(ctx, grace.ID, [][]byte{[]byte("c")}))

	require.ErrorIs(t, store.UseRecoveryCode(ctx, ada.ID, []byte("c"), at), domain.ErrNotFound, "someone else's")
	require.NoError(t, store.UseRecoveryCode(ctx, ada.ID, []byte("a"), at))
	require.ErrorIs(t, store.UseRecoveryCode(ctx, ada.ID, []byte("a"), at), domain.ErrNotFound, "once only")

	left, err := store.CountRecoveryCodes(ctx, ada.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, left)

	require.NoError(t, store.ReplaceRecoveryCodes(ctx, ada.ID, [][]byte{[]byte("d")}))
	require.ErrorIs(t, store.UseRecoveryCode(ctx, ada.ID, []byte("b"), at), domain.ErrNotFound, "replaced")

	left, err = store.CountRecoveryCodes(ctx, grace.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, left)
}

func testRecoveryRace(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	user := addUser(t, store, "ada@example.com")
	require.NoError(t, store.ReplaceRecoveryCodes(ctx, user.ID, [][]byte{[]byte("a")}))

	assert.Equal(t, 1, race(t, func() error {
		return store.InTx(ctx, func(tx ports.Store) error {
			return tx.UseRecoveryCode(ctx, user.ID, []byte("a"), at)
		})
	}))
}

func testAudit(t *testing.T, store ports.Store) {
	ctx := t.Context()
	user := addUser(t, store, "ada@example.com")

	client := domain.Client{IP: "100.64.0.7", DirectTailnet: true}
	require.NoError(t, store.AddAudit(ctx, domain.AuditFrom(client, &user.ID, domain.AuditLogin).
		On(domain.TargetUser, "x").With(map[string]any{"days": 7})))
	require.NoError(t, store.AddAudit(ctx, domain.AuditEntry{Action: domain.AuditPasswordReset}))

	page, err := store.AuditPage(ctx, 0, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, domain.AuditPasswordReset, page[0].Action, "newest first")
	assert.Nil(t, page[0].ActorID)
	assert.NotNil(t, page[0].Metadata)
	assert.Empty(t, page[0].Metadata)

	page, err = store.AuditPage(ctx, page[0].ID, 10)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, user.ID, *page[0].ActorID)
	assert.Equal(t, "ada@example.com", page[0].ActorEmail)
	assert.Equal(t, "Ada", page[0].ActorName)
	assert.Equal(t, "100.64.0.7", page[0].IP)
	assert.True(t, page[0].ViaTailnet)
	assert.InDelta(t, 7, page[0].Metadata["days"], 0)
	assert.False(t, page[0].CreatedAt.IsZero())
}

func testSettings(t *testing.T, store ports.Store) {
	ctx := t.Context()

	_, err := store.Setting(ctx, "a")
	require.ErrorIs(t, err, domain.ErrNotFound)

	for _, value := range []string{`{"n": 1}`, `{"n": 2}`} {
		require.NoError(t, store.PutSetting(ctx, "a", json.RawMessage(value)))

		saved, err := store.Setting(ctx, "a")
		require.NoError(t, err)
		assert.JSONEq(t, value, string(saved))
	}

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		saved, err := tx.LockSetting(ctx, "a")
		assert.JSONEq(t, `{"n": 2}`, string(saved))

		return err
	}))
}

func testPurge(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	user := addUser(t, store, "ada@example.com")

	for token, expires := range map[string]time.Time{"old": at, "new": at.Add(time.Hour)} {
		require.NoError(t, store.CreateSession(ctx, domain.Session{
			ID: uuid.New(), UserID: user.ID, TokenHash: []byte(token), ExpiresAt: expires, LastSeenAt: at,
		}))
		require.NoError(t, store.CreateDevice(ctx, domain.TrustedDevice{
			ID: uuid.New(), UserID: user.ID, TokenHash: []byte(token), ExpiresAt: expires, LastUsedAt: at,
		}))
	}

	require.NoError(t, store.PurgeExpired(ctx, at))

	// Asked as of an hour earlier, when the old ones were still good.
	sessions, err := store.Sessions(ctx, user.ID, at.Add(-time.Hour))
	require.NoError(t, err)
	assert.Len(t, sessions, 1)

	devices, err := store.Devices(ctx, user.ID, at.Add(-time.Hour))
	require.NoError(t, err)
	assert.Len(t, devices, 1)
}
