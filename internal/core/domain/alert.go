package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Limits on alerts.
const (
	MaxAlertChannels = 20
	MaxAlertRules    = 200
	MaxAlertMutes    = 100

	// MaxMute is how long something can be muted for at a time.
	MaxMute = 30 * 24 * time.Hour

	maxSignalKey     = 200
	maxEntityPattern = 200
	maxHoldSeconds   = 24 * 60 * 60
	maxMinSamples    = 100
	maxExpiryDays    = 365
	maxRenotifyHours = 7 * 24
)

// What applies to a rule that does not say otherwise.
const (
	DefaultHoldSeconds = 120
	DefaultMinSamples  = 2
	DefaultExpiryDays  = 14
	// DefaultRenotifyHours is for rules that are critical. The others say it once.
	DefaultRenotifyHours = 4
)

// ExpiryMilestones are the days before the end at which an expiry is brought up again.
var ExpiryMilestones = []int{14, 7, 3, 1}

// SourceArk is The Ark itself, as what an alert is about. Its source ID is uuid.Nil.
const SourceArk SourceKind = "ark"

// Signals that every source has, or that bookmarks have.
const (
	SignalUp         = MetricUp
	SignalLatency    = MetricLatency
	SignalAssertions = "assertion.passed"
	SignalTLSExpiry  = "tls_expires_at"
)

// ErrChatGone is wrapped by a channel when whoever it writes to does not want to hear from it any more.
var ErrChatGone = errors.New("the chat does not take messages any more")

// AlertSeverity is how bad it is when a rule fires.
type AlertSeverity string

// How bad it can be. What is critical is sent during quiet hours too.
const (
	SeverityWarning  AlertSeverity = "warning"
	SeverityCritical AlertSeverity = "critical"
)

// AlertRuleType is what a rule looks at.
type AlertRuleType string

// What a rule can look at.
const (
	// RuleStatus fires on how a source is doing or, with a signal, when a state is not as it should be.
	RuleStatus AlertRuleType = "status"
	// RuleThreshold compares a number.
	RuleThreshold AlertRuleType = "threshold"
	// RuleExpiry fires some days before something ends.
	RuleExpiry AlertRuleType = "expiry"
	// RuleNoData fires when nothing was heard for three times as long as usual.
	RuleNoData AlertRuleType = "no_data"
	// RuleAssertion fires when an answer is not as a bookmark expects it.
	RuleAssertion AlertRuleType = "assertion"
	// RuleArkEvent tells of something that happened to The Ark. There is no recovery from it.
	RuleArkEvent AlertRuleType = "ark_event"
)

// AlertScope says how many sources a rule is about.
type AlertScope string

// What a rule can be about.
const (
	ScopeSingle  AlertScope = "single"
	ScopeAllKind AlertScope = "all_kind"
)

// What can happen to The Ark. These are the signal keys of the rules for it.
const (
	ArkNewSignIn       = "auth.new_signin"
	ArkNewDevice       = "auth.new_device"
	ArkActionExecuted  = "action.executed"
	ArkUpdateAvailable = "update.available"
	ArkUpdateFailed    = "update.failed"
)

// ArkEventKinds lists them.
func ArkEventKinds() []string {
	return []string{ArkNewSignIn, ArkNewDevice, ArkActionExecuted, ArkUpdateAvailable, ArkUpdateFailed}
}

// ArkEvent is something that happened to The Ark.
type ArkEvent struct {
	Kind    string
	Summary string
	Detail  string
	At      time.Time
}

// CompareOp is how a number is compared with a threshold.
type CompareOp string

// The ways to compare.
const (
	OpAbove   CompareOp = "gt"
	OpAtLeast CompareOp = "gte"
	OpBelow   CompareOp = "lt"
	OpAtMost  CompareOp = "lte"
)

// Holds says whether value is on the side of limit that the operator names.
func (o CompareOp) Holds(value, limit float64) bool {
	switch o {
	case OpAbove:
		return value > limit
	case OpAtLeast:
		return value >= limit
	case OpBelow:
		return value < limit
	case OpAtMost:
		return value <= limit
	default:
		return false
	}
}

// Rising says whether it is high numbers that are bad.
func (o CompareOp) Rising() bool { return o == OpAbove || o == OpAtLeast }

// AlertRuleConfig is what else a rule needs, by its type. What is missing has a default.
type AlertRuleConfig struct {
	// HoldSeconds and MinSamples say how long, and how many times in a row, it has to be bad.
	HoldSeconds *int `json:"hold_seconds,omitempty" minimum:"0" maximum:"86400" doc:"How long it has to be bad before it fires. 120 unless set, and 0 for expiry and no_data"`
	MinSamples  *int `json:"min_samples,omitempty" minimum:"1" maximum:"100" doc:"How many times in a row it has to be bad before it fires. 2 unless set, and 1 for expiry and no_data"`
	// Statuses are those that are bad, for a status rule without a signal.
	Statuses []Status `json:"statuses,omitempty" nullable:"false" enum:"degraded,error" doc:"For a status rule without a signal: what is bad. Only error unless set"`
	// Op, FireValue and ClearValue are for a threshold. Between the two values, it stays as it is.
	Op         CompareOp `json:"op,omitempty" enum:"gt,gte,lt,lte" doc:"For a threshold rule. gt unless set"`
	FireValue  *float64  `json:"fire_value,omitempty" doc:"For a threshold rule: it fires beyond this"`
	ClearValue *float64  `json:"clear_value,omitempty" doc:"For a threshold rule: it is over once the value is beyond this again. The same as fire_value unless set"`
	// Days is for an expiry.
	Days *int `json:"days,omitempty" minimum:"1" maximum:"365" doc:"For an expiry rule: how many days before the end it fires. 14 unless set"`
	// RenotifyHours is after how long an alert that goes on is sent again, or 0 for never.
	RenotifyHours *int `json:"renotify_hours,omitempty" minimum:"0" maximum:"168" doc:"After how many hours an alert that goes on is sent again, 0 for never. 4 for a critical rule and 0 for a warning unless set"`
}

// AlertRule says what someone wants to be told of.
type AlertRule struct {
	ID         uuid.UUID
	Name       string
	Enabled    bool
	Severity   AlertSeverity
	Type       AlertRuleType
	Scope      AlertScope
	SourceKind SourceKind
	// ConnectorKind narrows ScopeAllKind down to the connectors of one plugin, unless empty.
	ConnectorKind ConnectorKind
	// SourceID is for ScopeSingle, and uuid.Nil otherwise.
	SourceID uuid.UUID
	// SignalKey is the key of a domain.Signal, or the kind of a domain.ArkEvent.
	SignalKey string
	// EntityPattern narrows the entities down, with * for anything. Empty is all of them.
	EntityPattern string
	Config        AlertRuleConfig
	// ChannelIDs are where it goes. Empty is every channel that is turned on.
	ChannelIDs []uuid.UUID
	// StarterKey says which of the starter pack it is, or is empty.
	StarterKey         string
	MutedUntil         *time.Time
	MuteUntilRecovered bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Hold is how long it has to be bad before the rule fires.
func (r AlertRule) Hold() time.Duration {
	if r.Config.HoldSeconds != nil {
		return time.Duration(*r.Config.HoldSeconds) * time.Second
	}

	if r.atOnce() {
		return 0
	}

	return DefaultHoldSeconds * time.Second
}

// MinSamples is how many times in a row it has to be bad before the rule fires.
func (r AlertRule) MinSamples() int {
	if r.Config.MinSamples != nil {
		return *r.Config.MinSamples
	}

	if r.atOnce() {
		return 1
	}

	return DefaultMinSamples
}

// atOnce is for what does not come and go: a date, or a silence that was long already.
func (r AlertRule) atOnce() bool {
	return r.Type == RuleExpiry || r.Type == RuleNoData || r.Type == RuleArkEvent
}

// RenotifyEvery is after how long an alert that goes on is sent again, or 0 for never.
func (r AlertRule) RenotifyEvery() time.Duration {
	if r.Config.RenotifyHours != nil {
		return time.Duration(*r.Config.RenotifyHours) * time.Hour
	}

	if r.Severity == SeverityCritical && r.Type != RuleExpiry {
		return DefaultRenotifyHours * time.Hour
	}

	return 0
}

// ExpiryDays is how many days before the end an expiry rule fires.
func (r AlertRule) ExpiryDays() int {
	if r.Config.Days != nil {
		return *r.Config.Days
	}

	return DefaultExpiryDays
}

// BadStatuses are those a status rule without a signal fires on.
func (r AlertRule) BadStatuses() []Status {
	if len(r.Config.Statuses) > 0 {
		return r.Config.Statuses
	}

	return []Status{StatusError}
}

// Muted says whether the rule itself is muted at a time.
func (r AlertRule) Muted(now time.Time) bool {
	return r.MuteUntilRecovered || (r.MutedUntil != nil && r.MutedUntil.After(now))
}

// About says whether the rule looks at a source. The kind is that of a connector.
func (r AlertRule) About(kind SourceKind, id uuid.UUID, connector ConnectorKind) bool {
	switch {
	case r.SourceKind != kind:
		return false
	case r.Scope == ScopeSingle:
		return r.SourceID == id
	default:
		return r.ConnectorKind == "" || r.ConnectorKind == connector
	}
}

// AboutEntity says whether the rule looks at an entity, by its name or by what people call it.
func (r AlertRule) AboutEntity(entity, label string) bool {
	return r.EntityPattern == "" || matches(r.EntityPattern, entity) || matches(r.EntityPattern, label)
}

// matches compares a text with a pattern in which * stands for anything, whatever the case.
func matches(pattern, text string) bool {
	parts := strings.Split(strings.ToLower(pattern), "*")
	text = strings.ToLower(text)

	if len(parts) == 1 {
		return parts[0] == text
	}

	rest, ok := strings.CutPrefix(text, parts[0])
	if !ok {
		return false
	}

	last := len(parts) - 1
	for _, part := range parts[1:last] {
		at := strings.Index(rest, part)
		if at < 0 {
			return false
		}

		rest = rest[at+len(part):]
	}

	return strings.HasSuffix(rest, parts[last])
}

// SameCondition says whether two versions of a rule look at the same things in the same way. If not,
// what is known by the old one says nothing about the new one.
func (r AlertRule) SameCondition(other AlertRule) bool {
	mine, mineErr := json.Marshal(r.condition())
	theirs, theirsErr := json.Marshal(other.condition())

	return mineErr == nil && theirsErr == nil && string(mine) == string(theirs)
}

func (r AlertRule) condition() any {
	config := r.Config
	// How often to say it again does not change what is bad.
	config.RenotifyHours = nil

	return []any{r.Enabled, r.Type, r.Scope, r.SourceKind, r.ConnectorKind, r.SourceID, r.SignalKey, r.EntityPattern, config}
}

// Normalize returns the rule ready to be stored, or says what is wrong with it. Whether there is such a
// source or channel is not looked at.
func (r AlertRule) Normalize() (AlertRule, error) {
	var err error

	if r.Name, err = NormalizeName(r.Name); err != nil {
		return AlertRule{}, err
	}

	if r.Severity == "" {
		r.Severity = SeverityWarning
	}

	if r.Severity != SeverityWarning && r.Severity != SeverityCritical {
		return AlertRule{}, Invalid("the severity must be one of warning and critical")
	}

	r.SignalKey, r.EntityPattern = strings.TrimSpace(r.SignalKey), strings.TrimSpace(r.EntityPattern)

	if len(r.SignalKey) > maxSignalKey || !cleanLine(r.SignalKey) || len(r.EntityPattern) > maxEntityPattern || !cleanLine(r.EntityPattern) {
		return AlertRule{}, Invalid("the signal and the entity must be at most %d characters, on one line", maxSignalKey)
	}

	for _, normalize := range []func(*AlertRule) error{
		(*AlertRule).normalizeType, (*AlertRule).normalizeTarget, (*AlertRule).normalizeConfig,
	} {
		if err := normalize(&r); err != nil {
			return AlertRule{}, err
		}
	}

	channels := make([]uuid.UUID, 0, len(r.ChannelIDs))

	for _, id := range r.ChannelIDs {
		if !slices.Contains(channels, id) {
			channels = append(channels, id)
		}
	}

	if r.ChannelIDs = channels; len(channels) > MaxAlertChannels {
		return AlertRule{}, Invalid("a rule can have at most %d channels", MaxAlertChannels)
	}

	return r, nil
}

func (r *AlertRule) normalizeType() error {
	switch r.Type {
	case RuleStatus, RuleNoData:
	case RuleThreshold, RuleExpiry:
		if r.SignalKey == "" {
			return Invalid("this rule needs a signal to look at")
		}
	case RuleAssertion:
		if r.SourceKind != SourceBookmark {
			return Invalid("only bookmarks have assertions")
		}

		r.SignalKey = SignalAssertions
	case RuleArkEvent:
		if !slices.Contains(ArkEventKinds(), r.SignalKey) {
			return Invalid("there is no event %q", r.SignalKey)
		}

		r.SourceKind, r.Scope, r.EntityPattern = SourceArk, ScopeSingle, ""
	default:
		return Invalid("the type must be one of status, threshold, expiry, no_data, assertion and ark_event")
	}

	if (r.SourceKind == SourceArk) != (r.Type == RuleArkEvent) {
		return Invalid("only rules of the type ark_event are about The Ark itself")
	}

	if r.SignalKey == "" {
		r.EntityPattern = ""
	}

	return nil
}

func (r *AlertRule) normalizeTarget() error {
	switch r.SourceKind {
	case SourceBookmark, SourceConnector:
	case SourceArk:
		r.SourceID, r.ConnectorKind = uuid.Nil, ""

		return nil
	default:
		return Invalid("a rule is about a bookmark, a connector or ark")
	}

	switch r.Scope {
	case ScopeSingle:
		if r.SourceID == uuid.Nil {
			return Invalid("choose what the rule is about")
		}

		r.ConnectorKind = ""
	case ScopeAllKind:
		r.SourceID = uuid.Nil

		if r.SourceKind == SourceBookmark {
			r.ConnectorKind = ""
		}

		if r.ConnectorKind != "" && !r.ConnectorKind.Valid() {
			return Invalid("%q is not a kind of connector", r.ConnectorKind)
		}
	default:
		return Invalid("the scope must be one of single and all_kind")
	}

	return nil
}

func (r *AlertRule) normalizeConfig() error {
	c := &r.Config

	for _, number := range []struct {
		value     *int
		low, high int
		what      string
	}{
		{c.HoldSeconds, 0, maxHoldSeconds, "the hold time in seconds"},
		{c.MinSamples, 1, maxMinSamples, "the number of samples"},
		{c.Days, 1, maxExpiryDays, "the number of days"},
		{c.RenotifyHours, 0, maxRenotifyHours, "the number of hours until it is sent again"},
	} {
		if number.value != nil && (*number.value < number.low || *number.value > number.high) {
			return Invalid("%s must be from %d to %d", number.what, number.low, number.high)
		}
	}

	if r.Type != RuleStatus || r.SignalKey != "" {
		c.Statuses = nil
	}

	for _, status := range c.Statuses {
		if status != StatusError && status != StatusDegraded {
			return Invalid("a status rule fires on degraded or error")
		}
	}

	if r.Type != RuleExpiry {
		c.Days = nil
	}

	if r.Type != RuleThreshold {
		c.Op, c.FireValue, c.ClearValue = "", nil, nil

		return nil
	}

	if c.Op == "" {
		c.Op = OpAbove
	}

	if !slices.Contains([]CompareOp{OpAbove, OpAtLeast, OpBelow, OpAtMost}, c.Op) {
		return Invalid("the comparison must be one of gt, gte, lt and lte")
	}

	if c.FireValue == nil || !finite(*c.FireValue) || (c.ClearValue != nil && !finite(*c.ClearValue)) {
		return Invalid("a threshold rule needs a number to compare with")
	}

	if c.ClearValue != nil && *c.ClearValue != *c.FireValue && (*c.ClearValue < *c.FireValue) != c.Op.Rising() {
		return Invalid("the value at which it is over must be on the other side of the one at which it fires")
	}

	return nil
}

// AlertPhase is how something that a rule looks at is doing.
type AlertPhase string

// How it can be doing.
const (
	PhaseOK AlertPhase = "ok"
	// PhasePending is bad, but not for long enough yet.
	PhasePending AlertPhase = "pending"
	PhaseFiring  AlertPhase = "firing"
	// PhaseNoData is firing because nothing was heard.
	PhaseNoData AlertPhase = "no_data"
)

// Firing says whether there is an incident.
func (p AlertPhase) Firing() bool { return p == PhaseFiring || p == PhaseNoData }

// AlertState is how one thing that a rule looks at is doing.
type AlertState struct {
	RuleID     uuid.UUID
	SourceKind SourceKind
	SourceID   uuid.UUID
	Entity     string

	Phase      AlertPhase
	FirstBadAt *time.Time
	// LastEvalAt is when it was last heard of.
	LastEvalAt time.Time
	BadSamples int
	LastValue  *float64
	// LastLabel is what people call the entity.
	LastLabel  string
	LastReason string
	// IncidentID is the incident that is going on, or uuid.Nil.
	IncidentID         uuid.UUID
	MutedUntil         *time.Time
	MuteUntilRecovered bool
	// LastNotifiedAt is when the incident that is going on was last sent, or nil.
	LastNotifiedAt *time.Time
	// ExpiryBucket is the last of the milestones that was reached, or 0.
	ExpiryBucket int
}

// Muted says whether the state itself is muted at a time.
func (s AlertState) Muted(now time.Time) bool {
	return s.MuteUntilRecovered || (s.MutedUntil != nil && s.MutedUntil.After(now))
}

// IncidentStatus is whether an incident is going on.
type IncidentStatus string

// The two there are.
const (
	IncidentFiring   IncidentStatus = "firing"
	IncidentResolved IncidentStatus = "resolved"
)

// AlertRefs is what a channel said about a message, such as its number, to refer to it later.
type AlertRefs map[string]string

// GroupDigest is the group of the deliveries that are held back until the quiet hours are over.
const GroupDigest = "digest"

// AlertIncident is one time that a rule fired. It outlives the rule.
type AlertIncident struct {
	ID uuid.UUID
	// RuleID is uuid.Nil once the rule is gone.
	RuleID      uuid.UUID
	RuleName    string
	Severity    AlertSeverity
	SourceKind  SourceKind
	SourceID    uuid.UUID
	SourceName  string
	Entity      string
	EntityLabel string
	Status      IncidentStatus
	Summary     string
	Detail      string
	StartedAt   time.Time
	ResolvedAt  *time.Time
	// Refs has what each channel said, by the ID of the channel.
	Refs map[string]AlertRefs
}

// AlertChannel is where alerts go.
type AlertChannel struct {
	ID uuid.UUID
	// Kind is the ID of the plugin that sends.
	Kind    string
	Name    string
	Enabled bool
	// Config is shown and exported, without what a chat was linked with.
	Config json.RawMessage
	// SealedSecret is the credentials, encrypted, or empty. It never leaves the server.
	SealedSecret string
	LastError    string
	LastSentAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// HasSecret says whether credentials are saved.
func (c AlertChannel) HasSecret() bool { return c.SealedSecret != "" }

// Normalize returns the channel ready to be stored, or says what is wrong with it. What is in the
// config is up to its plugin.
func (c AlertChannel) Normalize() (AlertChannel, error) {
	if !ValidSlug(c.Kind) {
		return AlertChannel{}, Invalid("%q is not a kind of channel", c.Kind)
	}

	var err error

	if c.Name, err = NormalizeName(c.Name); err != nil {
		return AlertChannel{}, err
	}

	if c.Config, err = normalizeObject(c.Config, "the channel's config"); err != nil {
		return AlertChannel{}, err
	}

	return c, nil
}

// AlertEvent is what a message is about.
type AlertEvent string

// What a message can be about.
const (
	AlertFire    AlertEvent = "fire"
	AlertResolve AlertEvent = "resolve"
	// AlertRenotify is about an incident that goes on.
	AlertRenotify AlertEvent = "renotify"
	// AlertDigest is what was held back during quiet hours.
	AlertDigest AlertEvent = "digest"
	AlertTest   AlertEvent = "test"
)

// DeliveryStatus is how far a delivery got.
type DeliveryStatus string

// How far it can get.
const (
	DeliveryPending DeliveryStatus = "pending"
	DeliverySent    DeliveryStatus = "sent"
	// DeliveryFailed is not tried again, as it would fail in the same way.
	DeliveryFailed DeliveryStatus = "failed"
	// DeliveryDead was tried too many times.
	DeliveryDead DeliveryStatus = "dead"
)

// AlertDelivery is one thing to tell one channel. Several can go out in one message.
type AlertDelivery struct {
	ID uuid.UUID
	// IncidentID is uuid.Nil once the incident is gone.
	IncidentID uuid.UUID
	ChannelID  uuid.UUID
	Event      AlertEvent
	Severity   AlertSeverity
	// GroupKey is the same for what may go out together.
	GroupKey      string
	Item          AlertItem
	Status        DeliveryStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	CreatedAt     time.Time
	SentAt        *time.Time
}

// AlertItem is one incident in a message.
type AlertItem struct {
	IncidentID uuid.UUID     `json:"incident_id"`
	Event      AlertEvent    `json:"event"`
	Severity   AlertSeverity `json:"severity"`
	// Title says what is the matter, such as pve-2 is offline, or that it is over.
	Title string `json:"title"`
	// Place says where that is, such as Proxmox · Home.
	Place      string     `json:"place,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	// Instant is for something that happened, and does not go on.
	Instant bool `json:"instant,omitempty"`
	// Refs is what the channel said when it was told that this began. It is not stored.
	Refs AlertRefs `json:"-"`
}

// AlertMessage is what a channel tells people.
type AlertMessage struct {
	Event AlertEvent
	// Severity is that of the worst item.
	Severity AlertSeverity
	// Title says it all on one line, and Text on several.
	Title string
	Text  string
	// Items has at least one incident, except in a test.
	Items []AlertItem
	// URL leads to where it can be looked at, or is empty.
	URL string
	At  time.Time
}

// AlertMute keeps everything about something quiet for a while.
type AlertMute struct {
	ID    uuid.UUID
	Scope MuteScope
	// SourceKind and SourceID are for MuteSource.
	SourceKind SourceKind
	SourceID   uuid.UUID
	Until      time.Time
	CreatedAt  time.Time
}

// MuteScope is what a mute is about.
type MuteScope string

// What a mute can be about.
const (
	MuteGlobal MuteScope = "global"
	MuteSource MuteScope = "source"
)

// Covers says whether the mute applies to a source at a time.
func (m AlertMute) Covers(kind SourceKind, id uuid.UUID, now time.Time) bool {
	return m.Until.After(now) && (m.Scope == MuteGlobal || (m.SourceKind == kind && m.SourceID == id))
}

// AlertLinkToken lets a chat be linked to a channel, once. Only a hash of it is kept.
type AlertLinkToken struct {
	TokenHash string
	ChannelID uuid.UUID
	CreatedAt time.Time
	ExpiresAt time.Time
}

// AlertChat is someone on the other side of a channel.
type AlertChat struct {
	ID   string
	Name string
}

// AlertChannelRuntime is a channel as its plugin needs it.
type AlertChannelRuntime struct {
	ID     uuid.UUID
	Config json.RawMessage
	Secret json.RawMessage
}

// AlertOverview is how everything is doing, in a few numbers.
type AlertOverview struct {
	Connectors []SourceSummary
	Bookmarks  []SourceSummary
	Firing     int
	// MutedUntil is until when everything is muted, or nil.
	MutedUntil *time.Time
}

// SourceSummary is how one source is doing.
type SourceSummary struct {
	Name   string
	Status Status
	Reason string
}

// Observation is a snapshot that is being stored, with what it is of.
type Observation struct {
	Snapshot Snapshot
	// Reason says why the status is not ok.
	Reason string
	// Connector or Bookmark is the source.
	Connector *Connector
	Bookmark  *Bookmark
}

// UptimeDay is how a source was doing on one day, in UTC.
type UptimeDay struct {
	SourceKind   SourceKind
	SourceID     uuid.UUID
	Day          time.Time
	Total        int
	OK           int
	Degraded     int
	Error        int
	LatencySumMS float64
	LatencyCount int
}

// Add counts one measurement.
func (d UptimeDay) Add(status Status, latencyMS *int) UptimeDay {
	d.Total++

	switch status {
	case StatusOK:
		d.OK++
	case StatusDegraded:
		d.Degraded++
	case StatusError:
		d.Error++
	case StatusUnknown:
	}

	if latencyMS != nil {
		d.LatencySumMS += float64(*latencyMS)
		d.LatencyCount++
	}

	return d
}

// QuietHours is when warnings wait for the morning.
type QuietHours struct {
	Enabled bool
	// Start and End are times of day, such as 23:00. An end before the start is on the next day.
	Start string
	End   string
	// Timezone is a name such as Europe/Berlin.
	Timezone string
}

// DefaultQuietHours is what applies until someone chooses.
func DefaultQuietHours() QuietHours { return QuietHours{Start: "23:00", End: "08:00", Timezone: "UTC"} }

const clock = "15:04"

// Normalize says what is wrong with the quiet hours, if anything.
func (q QuietHours) Normalize() (QuietHours, error) {
	q.Start, q.End, q.Timezone = strings.TrimSpace(q.Start), strings.TrimSpace(q.End), strings.TrimSpace(q.Timezone)

	for _, at := range []string{q.Start, q.End} {
		if parsed, err := time.Parse(clock, at); err != nil || parsed.Format(clock) != at {
			return QuietHours{}, Invalid("quiet hours start and end at a time such as 23:00")
		}
	}

	// Local would be that of the machine, whatever that is.
	if _, err := time.LoadLocation(q.Timezone); err != nil || q.Timezone == "" || strings.EqualFold(q.Timezone, "local") {
		return QuietHours{}, Invalid("the time zone must be a name such as Europe/Berlin")
	}

	if q.Enabled && q.Start == q.End {
		return QuietHours{}, Invalid("quiet hours must not start and end at the same time")
	}

	return q, nil
}

// Cover says whether a time is within the quiet hours.
func (q QuietHours) Cover(at time.Time) bool {
	if !q.Enabled {
		return false
	}

	zone, err := time.LoadLocation(q.Timezone)
	if err != nil {
		// Rather one message at night than none at all.
		return false
	}

	// Both are written with two digits, so they compare as texts.
	now := at.In(zone).Format(clock)
	if q.Start < q.End {
		return now >= q.Start && now < q.End
	}

	return now >= q.Start || now < q.End
}
