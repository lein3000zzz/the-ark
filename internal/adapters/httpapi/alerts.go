package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
)

const (
	alertsPath   = basePath + "/alerts"
	webhooksPath = basePath + "/webhooks"

	telegramKind = "telegram"
	// maxUpdate is how large a call of Telegram can be. A message has 4096 characters at most.
	maxUpdate = 256 * 1024
)

var alertsTag = []string{"Alerts"}

// AlertChannelSettings is a channel as it is entered.
type AlertChannelSettings struct {
	Name    string         `json:"name" minLength:"1" maxLength:"100"`
	Enabled *bool          `json:"enabled,omitempty" doc:"Whether anything is sent to it, which is so unless this says otherwise"`
	Config  map[string]any `json:"config,omitempty" doc:"The fields are those of the config_schema of the plugin"`
	Secret  map[string]any `json:"secret,omitempty" writeOnly:"true" doc:"The credentials, which are never shown again. The fields are those of the secret_schema of the plugin. One that is empty or missing keeps the saved one, and null removes it"`
}

func (r AlertChannelSettings) input() (alerts.ChannelInput, error) {
	config, err := objectFrom(r.Config)
	if err != nil {
		return alerts.ChannelInput{}, err
	}

	secret, err := objectFrom(r.Secret)
	if err != nil {
		return alerts.ChannelInput{}, err
	}

	return alerts.ChannelInput{Name: r.Name, Enabled: r.Enabled == nil || *r.Enabled, Config: config, Secret: secret}, nil
}

// AlertChannelRequest is a new channel.
type AlertChannelRequest struct {
	Kind string `json:"kind" pattern:"^[a-z][a-z0-9_-]{1,31}$" patternDescription:"the name of a kind" doc:"The id of a plugin of the category alert_channel"`

	AlertChannelSettings
}

// AlertChannelBody is a channel and how sending to it goes. The credentials are never shown.
type AlertChannelBody struct {
	ID           uuid.UUID      `json:"id" format:"uuid"`
	Kind         string         `json:"kind" doc:"The id of its plugin"`
	Name         string         `json:"name"`
	Enabled      bool           `json:"enabled"`
	Config       map[string]any `json:"config"`
	SecretFields []string       `json:"secret_fields" nullable:"false" doc:"The names of the credentials that are saved"`
	Linkable     bool           `json:"linkable" doc:"Whether a chat has to be linked to it before anything can be sent"`
	LinkedTo     string         `json:"linked_to,omitempty" doc:"The name of the chat that is linked. Missing if there is none"`
	LastError    string         `json:"last_error" doc:"Why the last message could not be sent, or empty"`
	LastSentAt   *time.Time     `json:"last_sent_at" doc:"Null before the first message"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

type alertChannelOutput struct{ Body AlertChannelBody }

// AlertChannelList is the channels, the oldest first.
type AlertChannelList struct {
	Channels []AlertChannelBody      `json:"channels" nullable:"false"`
	Kinds    []domain.PluginManifest `json:"kinds" nullable:"false" doc:"The plugins that there can be channels of"`
}

type alertChannelsOutput struct{ Body AlertChannelList }

// AlertTestReport is how a test went.
type AlertTestReport struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty" doc:"What the other side said"`
	Error   string `json:"error,omitempty" doc:"Why it did not work"`
}

type alertTestOutput struct{ Body AlertTestReport }

// AlertLink is what to open to link a chat.
type AlertLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type alertLinkOutput struct{ Body AlertLink }

// AlertRuleSettings is a rule as it is entered.
type AlertRuleSettings struct {
	Name          string                 `json:"name" minLength:"1" maxLength:"100"`
	Enabled       *bool                  `json:"enabled,omitempty" doc:"Which it is unless this says otherwise"`
	Severity      string                 `json:"severity" enum:"warning,critical" doc:"What is critical is sent during quiet hours too"`
	RuleType      string                 `json:"rule_type" enum:"status,threshold,expiry,no_data,assertion,ark_event"`
	TargetScope   string                 `json:"target_scope" enum:"single,all_kind"`
	SourceKind    string                 `json:"source_kind" enum:"bookmark,connector,ark"`
	ConnectorKind string                 `json:"connector_kind,omitempty" maxLength:"32" doc:"For all_kind: only the connectors of this plugin"`
	SourceID      *uuid.UUID             `json:"source_id,omitempty" format:"uuid" doc:"For single: the bookmark or connector"`
	SignalKey     string                 `json:"signal_key,omitempty" maxLength:"200" doc:"The key of a signal, or the event of an ark_event rule. A status or no_data rule without one is about the source as a whole"`
	EntityPattern string                 `json:"entity_pattern,omitempty" maxLength:"200" doc:"Only the entities whose id or name is this, where * is anything"`
	Config        domain.AlertRuleConfig `json:"config,omitempty"`
	ChannelIDs    []uuid.UUID            `json:"channel_ids,omitempty" nullable:"false" maxItems:"20" doc:"Where it goes. Empty is every channel that is turned on"`
}

func (r AlertRuleSettings) rule(id uuid.UUID) domain.AlertRule {
	rule := domain.AlertRule{
		ID: id, Name: r.Name, Enabled: r.Enabled == nil || *r.Enabled, Severity: domain.AlertSeverity(r.Severity),
		Type: domain.AlertRuleType(r.RuleType), Scope: domain.AlertScope(r.TargetScope), SourceKind: domain.SourceKind(r.SourceKind),
		ConnectorKind: domain.ConnectorKind(r.ConnectorKind), SignalKey: r.SignalKey, EntityPattern: r.EntityPattern,
		Config: r.Config, ChannelIDs: r.ChannelIDs,
	}

	if r.SourceID != nil {
		rule.SourceID = *r.SourceID
	}

	return rule
}

// AlertRuleBody is a rule and how what it looks at is doing.
type AlertRuleBody struct {
	ID                 uuid.UUID              `json:"id" format:"uuid"`
	Name               string                 `json:"name"`
	Enabled            bool                   `json:"enabled"`
	Severity           string                 `json:"severity" enum:"warning,critical"`
	RuleType           string                 `json:"rule_type" enum:"status,threshold,expiry,no_data,assertion,ark_event"`
	TargetScope        string                 `json:"target_scope" enum:"single,all_kind"`
	SourceKind         string                 `json:"source_kind" enum:"bookmark,connector,ark"`
	ConnectorKind      string                 `json:"connector_kind"`
	SourceID           *uuid.UUID             `json:"source_id" format:"uuid" doc:"Null unless it is about a single source"`
	SignalKey          string                 `json:"signal_key"`
	EntityPattern      string                 `json:"entity_pattern"`
	Config             domain.AlertRuleConfig `json:"config"`
	ChannelIDs         []uuid.UUID            `json:"channel_ids" nullable:"false" doc:"Empty is every channel that is turned on"`
	StarterKey         string                 `json:"starter_key" doc:"Which of the starter pack it is, or empty"`
	MutedUntil         *time.Time             `json:"muted_until" doc:"Null if it is not muted for a time. It may have passed"`
	MuteUntilRecovered bool                   `json:"mute_until_recovered"`
	Firing             int                    `json:"firing" doc:"How many things fire now"`
	Pending            int                    `json:"pending" doc:"How many are bad, but not for long enough yet"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
}

type alertRuleOutput struct{ Body AlertRuleBody }

// AlertRuleList is the rules, the oldest first.
type AlertRuleList struct {
	Rules []AlertRuleBody `json:"rules" nullable:"false"`
}

type alertRulesOutput struct{ Body AlertRuleList }

// AlertPreviewEvent is something that a rule would have said.
type AlertPreviewEvent struct {
	At     time.Time `json:"at"`
	Event  string    `json:"event" enum:"fire,resolve,renotify"`
	Source string    `json:"source"`
	Title  string    `json:"title"`
}

// AlertPreview is what a rule would have done lately.
type AlertPreview struct {
	FireCount          int                 `json:"fire_count"`
	SampleEvents       []AlertPreviewEvent `json:"sample_events" nullable:"false" doc:"The latest ones, the newest first"`
	EvaluatedSnapshots int                 `json:"evaluated_snapshots"`
	Sources            int                 `json:"sources" doc:"How many sources those are of"`
	Since              time.Time           `json:"since"`
	Truncated          bool                `json:"truncated" doc:"Whether there was no time for all of it"`
}

type alertPreviewOutput struct{ Body AlertPreview }

// AlertReading is what a rule sees of one thing now.
type AlertReading struct {
	SourceKind  string    `json:"source_kind" enum:"bookmark,connector"`
	SourceID    uuid.UUID `json:"source_id" format:"uuid"`
	SourceName  string    `json:"source_name"`
	Entity      string    `json:"entity"`
	EntityLabel string    `json:"entity_label"`
	SignalLabel string    `json:"signal_label"`
	Unit        string    `json:"unit"`
	Value       *float64  `json:"value"`
	Status      string    `json:"status" enum:"unknown,ok,degraded,error" doc:"That of the source"`
	Bad         bool      `json:"bad" doc:"Whether the condition of the rule is met"`
	Text        string    `json:"text"`
	At          time.Time `json:"at"`
}

// AlertRuleTest is what a rule would do now.
type AlertRuleTest struct {
	WouldFire bool           `json:"would_fire" doc:"Whether the condition is met. The rule waits for its hold time before it fires"`
	Readings  []AlertReading `json:"readings" nullable:"false"`
}

type alertRuleTestOutput struct{ Body AlertRuleTest }

// AlertMuteLength says for how long to mute something.
type AlertMuteLength struct {
	Minutes        int  `json:"minutes,omitempty" minimum:"1" maximum:"43200"`
	UntilRecovered bool `json:"until_recovered,omitempty" doc:"Instead of minutes: until it is over"`
}

func (l AlertMuteLength) length() (time.Duration, error) {
	if l.UntilRecovered == (l.Minutes > 0) {
		return 0, domain.Invalid("say either for how many minutes, or until it is over")
	}

	return time.Duration(l.Minutes) * time.Minute, nil
}

// AlertRuleMuteRequest mutes a rule, or one thing that it is about.
type AlertRuleMuteRequest struct {
	AlertMuteLength

	IncidentID *uuid.UUID `json:"incident_id,omitempty" format:"uuid" doc:"Only what this incident of the rule is about"`
}

// StarterRuleBody is one of the rules that most people want.
type StarterRuleBody struct {
	Key           string     `json:"key"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Severity      string     `json:"severity" enum:"warning,critical"`
	SourceKind    string     `json:"source_kind" enum:"bookmark,connector,ark"`
	ConnectorKind string     `json:"connector_kind" doc:"The plugin it is about, or empty"`
	Enabled       bool       `json:"enabled"`
	RuleID        *uuid.UUID `json:"rule_id" format:"uuid" doc:"Null until it is turned on for the first time"`
}

// StarterPackBody is the rules that most people want.
type StarterPackBody struct {
	Rules []StarterRuleBody `json:"rules" nullable:"false"`
}

type starterPackOutput struct{ Body StarterPackBody }

// StarterPackRequest turns one of them on or off.
type StarterPackRequest struct {
	Key     string `json:"key" maxLength:"64"`
	Enabled bool   `json:"enabled"`
}

// AlertIncidentBody is one time that a rule fired.
type AlertIncidentBody struct {
	ID                 uuid.UUID  `json:"id" format:"uuid"`
	RuleID             *uuid.UUID `json:"rule_id" format:"uuid" doc:"Null once the rule is gone"`
	RuleName           string     `json:"rule_name"`
	Severity           string     `json:"severity" enum:"warning,critical"`
	SourceKind         string     `json:"source_kind" enum:"bookmark,connector,ark"`
	SourceID           *uuid.UUID `json:"source_id" format:"uuid"`
	SourceName         string     `json:"source_name"`
	Entity             string     `json:"entity"`
	EntityLabel        string     `json:"entity_label"`
	Status             string     `json:"status" enum:"firing,resolved"`
	Summary            string     `json:"summary"`
	Detail             string     `json:"detail"`
	StartedAt          time.Time  `json:"started_at"`
	ResolvedAt         *time.Time `json:"resolved_at" doc:"Null while it goes on"`
	MutedUntil         *time.Time `json:"muted_until" doc:"Until when what goes on is muted by itself, or null"`
	MuteUntilRecovered bool       `json:"mute_until_recovered" doc:"Whether it is muted until it is over"`
}

// AlertIncidentList is incidents, the newest first.
type AlertIncidentList struct {
	Incidents   []AlertIncidentBody `json:"incidents" nullable:"false"`
	FiringCount int                 `json:"firing_count" doc:"How many go on now, whether or not they are in the list"`
}

type alertIncidentsOutput struct{ Body AlertIncidentList }

type alertIncidentsInput struct {
	Status string    `query:"status" enum:"firing,resolved" doc:"Only these"`
	Before time.Time `query:"before" doc:"Only those that began before this"`
	Limit  int       `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

// AlertMuteRequest mutes everything, or everything about a source, for a while.
type AlertMuteRequest struct {
	Scope      string     `json:"scope" enum:"global,source"`
	SourceKind string     `json:"source_kind,omitempty" enum:"bookmark,connector"`
	SourceID   *uuid.UUID `json:"source_id,omitempty" format:"uuid"`
	Minutes    int        `json:"minutes" minimum:"1" maximum:"43200"`
}

// AlertMuteBody is something that is muted.
type AlertMuteBody struct {
	ID         uuid.UUID  `json:"id" format:"uuid"`
	Scope      string     `json:"scope" enum:"global,source"`
	SourceKind string     `json:"source_kind,omitempty"`
	SourceID   *uuid.UUID `json:"source_id,omitempty" format:"uuid"`
	Until      time.Time  `json:"until"`
	CreatedAt  time.Time  `json:"created_at"`
}

type alertMuteOutput struct{ Body AlertMuteBody }

// AlertMuteList is what is muted now.
type AlertMuteList struct {
	Mutes []AlertMuteBody `json:"mutes" nullable:"false"`
}

type alertMutesOutput struct{ Body AlertMuteList }

// QuietHoursBody is when warnings wait for a summary.
type QuietHoursBody struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" patternDescription:"a time such as 23:00" example:"23:00"`
	End      string `json:"end" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" patternDescription:"a time such as 08:00" example:"08:00" doc:"On the next day if it is before the start"`
	Timezone string `json:"timezone" maxLength:"64" example:"Europe/Berlin"`
}

// AlertSettingsRequest replaces what applies to all alerts.
type AlertSettingsRequest struct {
	QuietHours           QuietHoursBody `json:"quiet_hours"`
	HeartbeatEnabled     bool           `json:"heartbeat_enabled"`
	HeartbeatIntervalSec int            `json:"heartbeat_interval_sec,omitempty" minimum:"60" maximum:"3600" default:"300"`
	HeartbeatURL         string         `json:"heartbeat_url,omitempty" writeOnly:"true" maxLength:"2048" doc:"What to call while The Ark is well. It is never shown again. Empty keeps the saved one"`
	ForgetHeartbeatURL   bool           `json:"forget_heartbeat_url,omitempty" doc:"Remove the saved address"`
}

// AlertSettingsBody is what applies to all alerts.
type AlertSettingsBody struct {
	QuietHours           QuietHoursBody `json:"quiet_hours"`
	QuietNow             bool           `json:"quiet_now" doc:"Whether warnings are held back now"`
	HeartbeatEnabled     bool           `json:"heartbeat_enabled"`
	HeartbeatIntervalSec int            `json:"heartbeat_interval_sec"`
	HasHeartbeatURL      bool           `json:"has_heartbeat_url" doc:"Whether an address is saved"`
	LastPingAt           *time.Time     `json:"last_ping_at" doc:"When the last heartbeat arrived. Null before that"`
	LastError            string         `json:"last_error" doc:"Why the last one did not, or empty"`
}

type alertSettingsOutput struct{ Body AlertSettingsBody }

// AlertSignalBody is one thing about a source that a rule can look at.
type AlertSignalBody struct {
	Key         string     `json:"key"`
	Label       string     `json:"label"`
	Entity      string     `json:"entity" doc:"The one of several that it is about, or empty for the source as a whole"`
	EntityLabel string     `json:"entity_label"`
	Unit        string     `json:"unit"`
	Kind        string     `json:"kind" enum:"numeric,state,expiry" doc:"numeric is for threshold rules, state for status rules, and expiry for expiry rules"`
	Value       float64    `json:"value" doc:"For a state, 1 is as it should be. For an expiry, the days that are left"`
	Timestamp   *time.Time `json:"timestamp,omitempty" doc:"When an expiry ends"`
}

// AlertSourceBody is a source and what a rule can look at.
type AlertSourceBody struct {
	SourceKind    string            `json:"source_kind" enum:"bookmark,connector"`
	SourceID      uuid.UUID         `json:"source_id" format:"uuid"`
	SourceName    string            `json:"source_name"`
	ConnectorKind string            `json:"connector_kind"`
	Status        string            `json:"status" enum:"unknown,ok,degraded,error"`
	Signals       []AlertSignalBody `json:"signals" nullable:"false" doc:"As of the last time that it was looked at"`
}

// AlertSignalList is everything that a rule can look at.
type AlertSignalList struct {
	Sources   []AlertSourceBody `json:"sources" nullable:"false" doc:"Those that are watched"`
	ArkEvents []string          `json:"ark_events" nullable:"false" doc:"The signal keys of ark_event rules"`
}

type alertSignalsOutput struct{ Body AlertSignalList }

type telegramWebhookInput struct {
	ID      uuid.UUID `path:"id" format:"uuid"`
	Token   string    `header:"X-Telegram-Bot-Api-Secret-Token" maxLength:"256"`
	RawBody []byte    `contentType:"application/json"`
}

func (h *handlers) registerAlerts() {
	h.registerAlertChannels()
	h.registerAlertRules()
	h.registerAlertState()

	// Whoever calls has no session, but the token that was given to Telegram for this channel alone.
	huma.Register(h.api, huma.Operation{
		OperationID:   "receive-telegram-update",
		Method:        http.MethodPost,
		Path:          webhooksPath + "/telegram/{id}",
		Summary:       "What Telegram calls about a channel in webhook mode",
		Description:   "Only for Telegram, which sends the token that it was given for the channel. Anything else is not found.",
		Tags:          alertsTag,
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  maxUpdate,
		// What is in it is up to Telegram, and is read only once the token was looked at.
		SkipValidateBody: true,
		Errors:           []int{http.StatusNotFound},
	}, h.receiveTelegram)
}

func (h *handlers) registerAlertChannels() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-alert-channels",
		Method:      http.MethodGet,
		Path:        alertsPath + "/channels",
		Summary:     "Where alerts go",
		Tags:        alertsTag,
	}), h.listAlertChannels)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-alert-channel",
		Method:        http.MethodPost,
		Path:          alertsPath + "/channels",
		Summary:       "Add a channel",
		Tags:          alertsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createAlertChannel)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-alert-channel",
		Method:      http.MethodPut,
		Path:        alertsPath + "/channels/{id}",
		Summary:     "Replace a channel's settings",
		Description: "With other credentials, a chat has to be linked again.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateAlertChannel)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-alert-channel",
		Method:        http.MethodDelete,
		Path:          alertsPath + "/channels/{id}",
		Summary:       "Remove a channel",
		Description:   "A rule that was for this channel alone goes to every channel from then on.",
		Tags:          alertsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteAlertChannel)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "test-alert-channel",
		Method:      http.MethodPost,
		Path:        alertsPath + "/channels/{id}/test",
		Summary:     "Send a test to a channel",
		Description: "Answers 200 whether or not it was sent, and says which.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.testAlertChannel)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "link-telegram-chat",
		Method:      http.MethodPost,
		Path:        alertsPath + "/channels/{id}/telegram/link",
		Summary:     "Make an address that links the chat of whoever opens it",
		Description: "It works once, for ten minutes.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity},
	}), h.linkTelegram)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "unlink-telegram-chat",
		Method:      http.MethodPost,
		Path:        alertsPath + "/channels/{id}/telegram/unlink",
		Summary:     "Have a channel forget its chat",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.unlinkTelegram)
}

func (h *handlers) registerAlertRules() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-alert-rules",
		Method:      http.MethodGet,
		Path:        alertsPath + "/rules",
		Summary:     "What there are alerts about",
		Tags:        alertsTag,
	}), h.listAlertRules)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-alert-rule",
		Method:        http.MethodPost,
		Path:          alertsPath + "/rules",
		Summary:       "Add a rule",
		Tags:          alertsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "preview-alert-rule",
		Method:      http.MethodPost,
		Path:        alertsPath + "/rules/preview",
		Summary:     "What a rule would have done in the last 7 days",
		Description: "Goes through the stored snapshots. The rule does not have to be stored, and nothing is changed or sent. There is nothing to go through for ark_event rules.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.previewAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-alert-rule",
		Method:      http.MethodPut,
		Path:        alertsPath + "/rules/{id}",
		Summary:     "Replace a rule",
		Description: "If it now looks at something else, or in another way, what was going on by it ends without a word.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-alert-rule",
		Method:        http.MethodDelete,
		Path:          alertsPath + "/rules/{id}",
		Summary:       "Remove a rule",
		Description:   "Its incidents stay.",
		Tags:          alertsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "test-alert-rule",
		Method:      http.MethodPost,
		Path:        alertsPath + "/rules/{id}/test",
		Summary:     "What a rule sees now",
		Description: "Nothing is changed or sent.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.testAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "mute-alert-rule",
		Method:      http.MethodPost,
		Path:        alertsPath + "/rules/{id}/mute",
		Summary:     "Mute a rule, or one incident of it",
		Description: "What it looks at is watched all the same.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.muteAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "unmute-alert-rule",
		Method:      http.MethodDelete,
		Path:        alertsPath + "/rules/{id}/mute",
		Summary:     "End every mute of a rule, and of its incidents",
		Tags:        alertsTag,
		Errors:      []int{http.StatusNotFound},
	}), h.unmuteAlertRule)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-starter-pack",
		Method:      http.MethodGet,
		Path:        alertsPath + "/starter-pack",
		Summary:     "The rules that most people want",
		Tags:        alertsTag,
	}), h.getStarterPack)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "set-starter-rule",
		Method:      http.MethodPost,
		Path:        alertsPath + "/starter-pack",
		Summary:     "Turn one of them on or off",
		Description: "However often it is asked for, there is one rule. It keeps what was changed about it.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.setStarterRule)
}

func (h *handlers) registerAlertState() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-alert-incidents",
		Method:      http.MethodGet,
		Path:        alertsPath + "/incidents",
		Summary:     "What fired",
		Description: "Newest first.",
		Tags:        alertsTag,
	}), h.listAlertIncidents)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-alert-mutes",
		Method:      http.MethodGet,
		Path:        alertsPath + "/mutes",
		Summary:     "What is muted now, apart from rules and incidents",
		Tags:        alertsTag,
	}), h.listAlertMutes)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-alert-mute",
		Method:        http.MethodPost,
		Path:          alertsPath + "/mutes",
		Summary:       "Mute everything, or everything about a source",
		Description:   "It takes the place of a mute that is about the same.",
		Tags:          alertsTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createAlertMute)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-alert-mute",
		Method:        http.MethodDelete,
		Path:          alertsPath + "/mutes/{id}",
		Summary:       "End a mute early",
		Tags:          alertsTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteAlertMute)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-alert-settings",
		Method:      http.MethodGet,
		Path:        alertsPath + "/settings",
		Summary:     "Quiet hours and the heartbeat",
		Tags:        alertsTag,
	}), h.getAlertSettings)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-alert-settings",
		Method:      http.MethodPut,
		Path:        alertsPath + "/settings",
		Summary:     "Set the quiet hours and the heartbeat",
		Tags:        alertsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.putAlertSettings)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "test-alert-heartbeat",
		Method:      http.MethodPost,
		Path:        alertsPath + "/heartbeat/test",
		Summary:     "Send a heartbeat now",
		Description: "Answers 200 whether or not it arrived, and says which.",
		Tags:        alertsTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.testAlertHeartbeat)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-alert-signals",
		Method:      http.MethodGet,
		Path:        alertsPath + "/signals",
		Summary:     "Everything that a rule can look at",
		Tags:        alertsTag,
	}), h.listAlertSignals)
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}

	return &id
}

func alertChannelBody(view alerts.ChannelView) AlertChannelBody {
	body := AlertChannelBody{
		ID: view.ID, Kind: view.Kind, Name: view.Name, Enabled: view.Enabled, Config: objectBody(view.Config),
		SecretFields: view.SecretFields, Linkable: view.Linkable, LastError: view.LastError, LastSentAt: view.LastSentAt,
		CreatedAt: view.CreatedAt, UpdatedAt: view.UpdatedAt,
	}

	if view.Chat != nil {
		body.LinkedTo = cmp.Or(view.Chat.Name, view.Chat.ID)
	}

	return body
}

func (h *handlers) listAlertChannels(ctx context.Context, _ *struct{}) (*alertChannelsOutput, error) {
	channels, err := h.Alerts.Channels(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertChannelsOutput{Body: AlertChannelList{
		Channels: make([]AlertChannelBody, len(channels)), Kinds: h.Alerts.ChannelKinds(),
	}}
	for i, channel := range channels {
		out.Body.Channels[i] = alertChannelBody(channel)
	}

	return out, nil
}

func (h *handlers) createAlertChannel(ctx context.Context, in *struct{ Body AlertChannelRequest }) (*alertChannelOutput, error) {
	input, err := in.Body.input()
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	channel, err := h.Alerts.CreateChannel(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.Kind, input)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertChannelOutput{Body: alertChannelBody(channel)}, nil
}

func (h *handlers) updateAlertChannel(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body AlertChannelSettings
},
) (*alertChannelOutput, error) {
	input, err := in.Body.input()
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	channel, err := h.Alerts.UpdateChannel(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID, input)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertChannelOutput{Body: alertChannelBody(channel)}, nil
}

func (h *handlers) deleteAlertChannel(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Alerts.DeleteChannel(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

// testAlertChannel answers 200 for a failure too, as testMail does.
func (h *handlers) testAlertChannel(ctx context.Context, in *idInput) (*alertTestOutput, error) {
	result, failure, err := h.Alerts.TestChannel(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	if failure != nil {
		return &alertTestOutput{Body: AlertTestReport{Error: sentence(failure.Error())}}, nil
	}

	return &alertTestOutput{Body: AlertTestReport{OK: true, Message: result.Message}}, nil
}

func (h *handlers) linkTelegram(ctx context.Context, in *idInput) (*alertLinkOutput, error) {
	link, err := h.Alerts.LinkChannel(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertLinkOutput{Body: AlertLink{URL: link.URL, ExpiresAt: link.ExpiresAt}}, nil
}

func (h *handlers) unlinkTelegram(ctx context.Context, in *idInput) (*alertChannelOutput, error) {
	channel, err := h.Alerts.UnlinkChannel(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertChannelOutput{Body: alertChannelBody(channel)}, nil
}

func (h *handlers) receiveTelegram(ctx context.Context, in *telegramWebhookInput) (*struct{}, error) {
	if err := h.Alerts.ReceiveWebhook(ctx, telegramKind, in.ID, in.Token, in.RawBody); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func alertRuleBody(rule alerts.RuleView) AlertRuleBody {
	return AlertRuleBody{
		ID: rule.ID, Name: rule.Name, Enabled: rule.Enabled, Severity: string(rule.Severity), RuleType: string(rule.Type),
		TargetScope: string(rule.Scope), SourceKind: string(rule.SourceKind), ConnectorKind: string(rule.ConnectorKind),
		SourceID: optionalID(rule.SourceID), SignalKey: rule.SignalKey, EntityPattern: rule.EntityPattern, Config: rule.Config,
		ChannelIDs: append([]uuid.UUID{}, rule.ChannelIDs...), StarterKey: rule.StarterKey, MutedUntil: rule.MutedUntil,
		MuteUntilRecovered: rule.MuteUntilRecovered, Firing: rule.Firing, Pending: rule.Pending,
		CreatedAt: rule.CreatedAt, UpdatedAt: rule.UpdatedAt,
	}
}

func (h *handlers) alertRule(ctx context.Context, rule alerts.RuleView, err error) (*alertRuleOutput, error) {
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertRuleOutput{Body: alertRuleBody(rule)}, nil
}

func (h *handlers) listAlertRules(ctx context.Context, _ *struct{}) (*alertRulesOutput, error) {
	rules, err := h.Alerts.Rules(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertRulesOutput{Body: AlertRuleList{Rules: make([]AlertRuleBody, len(rules))}}
	for i, rule := range rules {
		out.Body.Rules[i] = alertRuleBody(rule)
	}

	return out, nil
}

func (h *handlers) createAlertRule(ctx context.Context, in *struct{ Body AlertRuleSettings }) (*alertRuleOutput, error) {
	rule, err := h.Alerts.CreateRule(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.rule(uuid.Nil))

	return h.alertRule(ctx, rule, err)
}

func (h *handlers) updateAlertRule(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body AlertRuleSettings
},
) (*alertRuleOutput, error) {
	rule, err := h.Alerts.UpdateRule(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.rule(in.ID))

	return h.alertRule(ctx, rule, err)
}

func (h *handlers) deleteAlertRule(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Alerts.DeleteRule(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) previewAlertRule(ctx context.Context, in *struct{ Body AlertRuleSettings }) (*alertPreviewOutput, error) {
	preview, err := h.Alerts.PreviewRule(ctx, in.Body.rule(uuid.Nil))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertPreviewOutput{Body: AlertPreview{
		FireCount: preview.FireCount, SampleEvents: make([]AlertPreviewEvent, len(preview.Events)), EvaluatedSnapshots: preview.Snapshots,
		Sources: preview.Sources, Since: preview.Since, Truncated: preview.Truncated,
	}}
	for i, event := range preview.Events {
		out.Body.SampleEvents[i] = AlertPreviewEvent{At: event.At, Event: string(event.Event), Source: event.Source, Title: event.Title}
	}

	return out, nil
}

func (h *handlers) testAlertRule(ctx context.Context, in *idInput) (*alertRuleTestOutput, error) {
	test, err := h.Alerts.TestRule(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertRuleTestOutput{Body: AlertRuleTest{WouldFire: test.WouldFire, Readings: make([]AlertReading, len(test.Readings))}}
	for i, reading := range test.Readings {
		out.Body.Readings[i] = AlertReading{
			SourceKind: string(reading.SourceKind), SourceID: reading.SourceID, SourceName: reading.SourceName, Entity: reading.Entity,
			EntityLabel: reading.Label, SignalLabel: reading.Signal, Unit: reading.Unit, Value: reading.Value,
			Status: string(reading.Status), Bad: reading.Bad, Text: reading.Text, At: reading.At,
		}
	}

	return out, nil
}

func (h *handlers) muteAlertRule(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body AlertRuleMuteRequest
},
) (*alertRuleOutput, error) {
	length, err := in.Body.length()
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	client, actor := visitorFrom(ctx).client, identityFrom(ctx).User.ID

	if in.Body.IncidentID == nil {
		rule, err := h.Alerts.MuteRule(ctx, client, actor, in.ID, length)

		return h.alertRule(ctx, rule, err)
	}

	rule, err := h.Alerts.MuteIncidentOf(ctx, client, actor, in.ID, *in.Body.IncidentID, length)

	return h.alertRule(ctx, rule, err)
}

func (h *handlers) unmuteAlertRule(ctx context.Context, in *idInput) (*alertRuleOutput, error) {
	rule, err := h.Alerts.UnmuteRule(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID)

	return h.alertRule(ctx, rule, err)
}

func (h *handlers) getStarterPack(ctx context.Context, _ *struct{}) (*starterPackOutput, error) {
	pack, err := h.Alerts.StarterPack(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &starterPackOutput{Body: StarterPackBody{Rules: make([]StarterRuleBody, len(pack))}}
	for i, starter := range pack {
		out.Body.Rules[i] = StarterRuleBody{
			Key: starter.Key, Name: starter.Rule.Name, Description: starter.Description, Severity: string(starter.Rule.Severity),
			SourceKind: string(starter.Rule.SourceKind), ConnectorKind: string(starter.Rule.ConnectorKind),
			Enabled: starter.Created && starter.Rule.Enabled, RuleID: optionalID(starter.Rule.ID),
		}
	}

	return out, nil
}

func (h *handlers) setStarterRule(ctx context.Context, in *struct{ Body StarterPackRequest }) (*starterPackOutput, error) {
	err := h.Alerts.SetStarter(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.Key, in.Body.Enabled)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return h.getStarterPack(ctx, nil)
}

func (h *handlers) listAlertIncidents(ctx context.Context, in *alertIncidentsInput) (*alertIncidentsOutput, error) {
	incidents, err := h.Alerts.IncidentViews(ctx, domain.IncidentStatus(in.Status), in.Before, in.Limit)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	firing, err := h.Alerts.CountFiring(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertIncidentsOutput{Body: AlertIncidentList{Incidents: make([]AlertIncidentBody, len(incidents)), FiringCount: firing}}
	for i, one := range incidents {
		out.Body.Incidents[i] = AlertIncidentBody{
			ID: one.ID, RuleID: optionalID(one.RuleID), RuleName: one.RuleName, Severity: string(one.Severity),
			SourceKind: string(one.SourceKind), SourceID: optionalID(one.SourceID), SourceName: one.SourceName,
			Entity: one.Entity, EntityLabel: one.EntityLabel, Status: string(one.Status), Summary: one.Summary, Detail: one.Detail,
			StartedAt: one.StartedAt, ResolvedAt: one.ResolvedAt, MutedUntil: one.MutedUntil, MuteUntilRecovered: one.MuteUntilRecovered,
		}
	}

	return out, nil
}

func alertMuteBody(mute domain.AlertMute) AlertMuteBody {
	return AlertMuteBody{
		ID: mute.ID, Scope: string(mute.Scope), SourceKind: string(mute.SourceKind), SourceID: optionalID(mute.SourceID),
		Until: mute.Until, CreatedAt: mute.CreatedAt,
	}
}

func (h *handlers) listAlertMutes(ctx context.Context, _ *struct{}) (*alertMutesOutput, error) {
	mutes, err := h.Alerts.Mutes(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertMutesOutput{Body: AlertMuteList{Mutes: make([]AlertMuteBody, len(mutes))}}
	for i, mute := range mutes {
		out.Body.Mutes[i] = alertMuteBody(mute)
	}

	return out, nil
}

func (h *handlers) createAlertMute(ctx context.Context, in *struct{ Body AlertMuteRequest }) (*alertMuteOutput, error) {
	mute := domain.AlertMute{Scope: domain.MuteScope(in.Body.Scope), SourceKind: domain.SourceKind(in.Body.SourceKind)}
	if in.Body.SourceID != nil {
		mute.SourceID = *in.Body.SourceID
	}

	actor := identityFrom(ctx).User.ID

	mute, err := h.Alerts.AddMute(ctx, domain.AuditFrom(visitorFrom(ctx).client, &actor, domain.AuditAlertMuted), mute,
		time.Duration(in.Body.Minutes)*time.Minute)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertMuteOutput{Body: alertMuteBody(mute)}, nil
}

func (h *handlers) deleteAlertMute(ctx context.Context, in *idInput) (*struct{}, error) {
	actor := identityFrom(ctx).User.ID

	if err := h.Alerts.EndMute(ctx, domain.AuditFrom(visitorFrom(ctx).client, &actor, domain.AuditAlertUnmuted), in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func alertSettingsBody(view alerts.SettingsView) AlertSettingsBody {
	return AlertSettingsBody{
		QuietHours: QuietHoursBody(view.QuietHours), QuietNow: view.QuietNow, HeartbeatEnabled: view.HeartbeatEnabled,
		HeartbeatIntervalSec: view.HeartbeatIntervalSec, HasHeartbeatURL: view.HasHeartbeatURL, LastPingAt: view.LastPingAt,
		LastError: view.LastPingError,
	}
}

func (h *handlers) getAlertSettings(ctx context.Context, _ *struct{}) (*alertSettingsOutput, error) {
	settings, err := h.Alerts.Settings(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertSettingsOutput{Body: alertSettingsBody(settings)}, nil
}

func (h *handlers) putAlertSettings(ctx context.Context, in *struct{ Body AlertSettingsRequest }) (*alertSettingsOutput, error) {
	settings, err := h.Alerts.SaveSettings(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, alerts.SettingsInput{
		Settings: alerts.Settings{
			QuietHours: domain.QuietHours(in.Body.QuietHours), HeartbeatEnabled: in.Body.HeartbeatEnabled,
			HeartbeatIntervalSec: in.Body.HeartbeatIntervalSec,
		},
		HeartbeatURL: in.Body.HeartbeatURL, ForgetURL: in.Body.ForgetHeartbeatURL,
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &alertSettingsOutput{Body: alertSettingsBody(settings)}, nil
}

func (h *handlers) testAlertHeartbeat(ctx context.Context, _ *struct{}) (*alertTestOutput, error) {
	failure, err := h.Alerts.TestHeartbeat(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	if failure != nil {
		return &alertTestOutput{Body: AlertTestReport{Error: sentence(failure.Error())}}, nil
	}

	return &alertTestOutput{Body: AlertTestReport{OK: true}}, nil
}

func (h *handlers) listAlertSignals(ctx context.Context, _ *struct{}) (*alertSignalsOutput, error) {
	sources, err := h.Alerts.Signals(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &alertSignalsOutput{Body: AlertSignalList{Sources: make([]AlertSourceBody, len(sources)), ArkEvents: domain.ArkEventKinds()}}

	for i, source := range sources {
		body := AlertSourceBody{
			SourceKind: string(source.Kind), SourceID: source.ID, SourceName: source.Name, ConnectorKind: string(source.Connector),
			Status: string(source.Status), Signals: make([]AlertSignalBody, len(source.Signals)),
		}

		for j, signal := range source.Signals {
			body.Signals[j] = AlertSignalBody{
				Key: signal.Key, Label: signal.Label, Entity: signal.Entity, EntityLabel: signal.EntityLabel, Unit: signal.Unit,
				Kind: string(signal.Kind), Value: signal.Value, Timestamp: signal.Timestamp,
			}
		}

		out.Body.Sources[i] = body
	}

	return out, nil
}
