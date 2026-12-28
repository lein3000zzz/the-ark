package domain

import (
	"time"

	"github.com/google/uuid"
)

// What the audit log records.
const (
	AuditSetup               = "auth.setup"
	AuditBootstrap           = "auth.bootstrap"
	AuditLogin               = "auth.login"
	AuditLoginTailnet        = "auth.login.tailnet"
	AuditLoginTrustedDevice  = "auth.login.trusted_device"
	AuditLogin2FA            = "auth.login.2fa"
	AuditLoginRecoveryCode   = "auth.login.recovery_code"
	AuditLoginFailed         = "auth.login.failed"
	AuditLoginLocked         = "auth.login.locked"
	AuditLogout              = "auth.logout"
	AuditPasswordChanged     = "auth.password.changed"
	AuditPasswordReset       = "auth.password.reset"
	AuditSecurityUpdated     = "auth.security.updated"
	AuditRecoveryRegenerated = "auth.recovery_codes.regenerated"
	Audit2FAReset            = "auth.2fa.reset"
	AuditSessionRevoked      = "auth.session.revoked"
	AuditDeviceRevoked       = "auth.device.revoked"
	AuditMailUpdated         = "settings.mail.updated"
	AuditMailTested          = "settings.mail.tested"
	AuditImported            = "settings.imported"
	AuditBookmarkCreated     = "bookmark.created"
	AuditBookmarkUpdated     = "bookmark.updated"
	AuditBookmarkDeleted     = "bookmark.deleted"
	AuditConnectorCreated    = "connector.created"
	AuditConnectorUpdated    = "connector.updated"
	AuditConnectorDeleted    = "connector.deleted"
	AuditEmbedCreated        = "embed.create"
	AuditEmbedUpdated        = "embed.update"
	AuditEmbedRotated        = "embed.rotate"
	AuditEmbedDeleted        = "embed.delete"
	AuditUpdateStarted       = "system.update.start"
	AuditUpdateFinished      = "system.update.finish"
	AuditUpdateNotices       = "settings.updates.updated"
	AuditAlertChannelCreated = "alert.channel.created"
	AuditAlertChannelUpdated = "alert.channel.updated"
	AuditAlertChannelDeleted = "alert.channel.deleted"
	AuditAlertChannelLinked  = "alert.channel.linked"
	AuditAlertChannelParted  = "alert.channel.unlinked"
	AuditAlertRuleCreated    = "alert.rule.created"
	AuditAlertRuleUpdated    = "alert.rule.updated"
	AuditAlertRuleDeleted    = "alert.rule.deleted"
	AuditAlertMuted          = "alert.muted"
	AuditAlertUnmuted        = "alert.unmuted"
	AuditAlertSettings       = "settings.alerts.updated"
	AuditPluginsScanned      = "plugins.scanned"
	AuditPluginInstalled     = "plugins.installed"
	AuditPluginApproved      = "plugins.approved"
	AuditPluginEnabled       = "plugins.enabled"
	AuditPluginDisabled      = "plugins.disabled"
	AuditPluginRestarted     = "plugins.restarted"
	AuditPluginUninstalled   = "plugins.uninstalled"
)

// What an entry can be about.
const (
	TargetUser          = "user"
	TargetSession       = "session"
	TargetDevice        = "device"
	TargetMail          = "mail"
	TargetConfiguration = "configuration"
	TargetBookmark      = "bookmark"
	TargetConnector     = "connector"
	TargetEmbed         = "embed"
	TargetRelease       = "release"
	TargetAlertChannel  = "alert_channel"
	TargetAlertRule     = "alert_rule"
	TargetAlertIncident = "alert_incident"
	TargetPlugin        = "plugin"
)

// How many entries one page of the audit log has.
const (
	DefaultAuditPage = 50
	MaxAuditPage     = 200
)

// AuditEntry is one thing that happened. Metadata must never hold a secret.
type AuditEntry struct {
	ID            int64
	ActorID       *uuid.UUID
	ActorEmail    string
	ActorName     string
	Action        string
	TargetType    string
	TargetID      string
	IP            string
	ViaCloudflare bool
	ViaTailnet    bool
	Metadata      map[string]any
	CreatedAt     time.Time
}

// AuditFrom starts an entry about something a client did.
func AuditFrom(client Client, actor *uuid.UUID, action string) AuditEntry {
	return AuditEntry{
		ActorID:       actor,
		Action:        action,
		IP:            client.IP,
		ViaCloudflare: client.ViaCloudflare || client.ViaTunnelProxy,
		ViaTailnet:    client.OnTailnet(),
	}
}

// On says what the action was done to.
func (e AuditEntry) On(targetType, targetID string) AuditEntry {
	e.TargetType, e.TargetID = targetType, targetID

	return e
}

// With adds details.
func (e AuditEntry) With(metadata map[string]any) AuditEntry {
	e.Metadata = metadata

	return e
}
