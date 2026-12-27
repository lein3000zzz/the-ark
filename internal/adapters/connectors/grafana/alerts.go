package grafana

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	stateFiring  = "firing"
	statePending = "pending"
	healthNoData = "nodata"
	healthError  = "error"

	maxAlerts   = 100
	maxProblems = 20
	maxLabels   = 20
	// maxEach is how many alerts Grafana is asked to send for each rule, the most important ones
	// first. A version that does not know of this sends all of them.
	maxEach = 50

	labelName = "alertname"
	labelRule = "__alert_rule_uid__"
	// labelFolder is added by Grafana itself, and the folder has a place of its own.
	labelFolder = "grafana_folder"
)

// uid is what Grafana gives out itself, and fits into a path.
var uid = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// alerting is what is known of the alerts. The numbers are of rules, and nil if not known.
type alerting struct {
	total, firing, pending, normal, noData, failed *int

	alerts   []alert
	problems []ruleProblem
}

type apiAlert struct {
	State       string            `json:"state"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	ActiveAt    rest.Time         `json:"activeAt"`
}

type apiRule struct {
	UID         string            `json:"uid"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	State       string            `json:"state"`
	Health      string            `json:"health"`
	LastError   string            `json:"lastError"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	ActiveAt    rest.Time         `json:"activeAt"`
	Alerts      []apiAlert        `json:"alerts"`
}

type apiGroup struct {
	// File is the folder.
	File  string    `json:"file"`
	Rules []apiRule `json:"rules"`
}

type apiRules struct {
	Data *struct {
		Groups []apiGroup `json:"groups"`
	} `json:"data"`
}

// alerting asks for the rules, or for the alerts alone if it may not see them.
func (s *session) alerting(ctx context.Context) (alerting, error) {
	var answer apiRules

	path := fmt.Sprintf("/api/prometheus/grafana/api/v1/rules?includeInternalLabels=true&limit_alerts=%d", maxEach)

	err := s.get(ctx, path, &answer)
	if err == nil && answer.Data == nil {
		err = errNoData
	}

	if err == nil {
		return s.fromRules(answer, s.silences(ctx, answer)), nil
	}

	if rest.IsStatus(err, http.StatusUnauthorized) {
		return alerting{}, err
	}

	found, fallbackErr := s.fromAlertmanager(ctx)
	if fallbackErr != nil {
		return alerting{}, err
	}

	return found, nil
}

func (s *session) fromRules(answer apiRules, silenced silences) alerting {
	var total, firing, pending, normal, noData, failed int

	found := alerting{
		total: &total, firing: &firing, pending: &pending, normal: &normal, noData: &noData, failed: &failed,
	}

	for _, group := range answer.Data.Groups {
		for _, rule := range group.Rules {
			// The others only record numbers.
			if rule.Type != "" && rule.Type != "alerting" {
				continue
			}

			total++

			switch state, health := ruleState(rule.State), strings.ToLower(rule.Health); {
			case state == stateFiring || rule.fires():
				firing++
			case state == statePending:
				pending++
			case health == healthError:
				failed++
			case health == healthNoData:
				noData++
			default:
				normal++
			}

			found.add(s, rule, group.File, silenced)
		}
	}

	found.sort()

	return found
}

// ruleState puts the states of a rule together: one that recovers still counts as firing, as it
// does for whoever was notified.
func ruleState(state string) string {
	switch strings.ToLower(state) {
	case stateFiring, "recovering":
		return stateFiring
	case statePending:
		return statePending
	default:
		return ""
	}
}

// fires says whether one of the rule's alerts does. A rule without a result does not fire by its
// own state, but Grafana sends an alert about that, unless the rule says otherwise.
func (r apiRule) fires() bool {
	return slices.ContainsFunc(r.Alerts, func(one apiAlert) bool {
		state, _ := alertState(one.State)

		return state == stateFiring
	})
}

// alertState reads the state of a single alert, such as Alerting (NoData).
func alertState(raw string) (state, reason string) {
	state, reason, _ = strings.Cut(strings.ToLower(raw), " ")
	reason = strings.Trim(reason, "()")

	switch state {
	case "alerting", stateFiring:
		return stateFiring, reason
	case "recovering", healthError, healthNoData:
		return stateFiring, cmp.Or(reason, state)
	case statePending:
		return statePending, reason
	default:
		return "", reason
	}
}

func (a *alerting) add(s *session, rule apiRule, folder string, silenced silences) {
	id, before := rule.UID, len(a.alerts)

	for _, one := range rule.Alerts {
		id = cmp.Or(id, one.Labels[labelRule])

		state, reason := alertState(one.State)
		if state == "" {
			continue
		}

		a.alerts = append(a.alerts, s.describe(described{
			name: rule.Name, state: state, reason: reason, folder: folder, rule: id, since: one.ActiveAt.Time,
			silenced: silenced[alertKey(id, one.Labels)],
			labels:   one.Labels, annotations: one.Annotations, more: rule.Annotations,
		}))
	}

	// One that is said to fire, without a word of what for, is still one to show.
	if state := ruleState(rule.State); state != "" && len(a.alerts) == before {
		a.alerts = append(a.alerts, s.describe(described{
			name: rule.Name, state: state, folder: folder, rule: id, since: rule.ActiveAt.Time,
			labels: rule.Labels, annotations: rule.Annotations,
		}))
	}

	if health := strings.ToLower(rule.Health); health == healthError || health == healthNoData {
		a.problems = append(a.problems, ruleProblem{
			Name: s.clean(rule.Name), Health: health, Message: s.clean(rule.LastError), RuleURL: s.ruleURL(id),
		})
	}
}

// described is an alert, from wherever it was read.
type described struct {
	name, state, reason, folder, rule string

	since    *time.Time
	silenced bool
	labels   map[string]string
	// more are the annotations of the rule, for what those of the alert do not say.
	annotations, more map[string]string
}

func (s *session) describe(from described) alert {
	name := cmp.Or(from.name, from.labels[labelName], "Alert")
	text := ""

	for _, key := range []string{"summary", "description", "message"} {
		text = cmp.Or(text, from.annotations[key], from.more[key])
	}

	labels := map[string]string{}

	for _, key := range slices.Sorted(maps.Keys(from.labels)) {
		// The name is there already, and what has two underscores is only for Grafana.
		if key == labelName || key == labelFolder || strings.HasPrefix(key, "__") || len(labels) == maxLabels {
			continue
		}

		labels[s.clean(key)] = s.clean(from.labels[key])
	}

	return alert{
		Name: s.clean(name), State: from.state, Reason: s.clean(from.reason), Labels: labels, Summary: s.clean(text),
		Folder: s.clean(cmp.Or(from.folder, from.labels[labelFolder])), ActiveSince: from.since, Silenced: from.silenced,
		RuleUID: safeUID(from.rule), RuleURL: s.ruleURL(from.rule), SilenceURL: s.silenceURL(name, from.labels),
	}
}

func safeUID(raw string) string {
	if !uid.MatchString(raw) {
		return ""
	}

	return raw
}

func (s *session) ruleURL(rule string) string {
	if safeUID(rule) == "" {
		return ""
	}

	return s.config.baseURL + "/alerting/grafana/" + rule + "/view"
}

// silenceURL opens the form for a new silence, filled in for just this alert. There is none for an
// alert that has the token in it, which would end up in the link.
func (s *session) silenceURL(name string, labels map[string]string) string {
	for key, value := range labels {
		if text := name + " " + key + " " + value; rest.Hide(text, []string{s.token}) != text {
			return ""
		}
	}

	query := url.Values{"alertmanager": {"grafana"}, "matcher": {labelName + "=" + name}}

	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if key != labelName && !strings.HasPrefix(key, "__") {
			query.Add("matcher", key+"="+labels[key])
		}
	}

	return s.config.baseURL + "/alerting/silence/new?" + query.Encode()
}

// sort puts what fires first, and of that what has done so the longest, and leaves out what is
// too much.
func (a *alerting) sort() {
	slices.SortStableFunc(a.alerts, func(one, other alert) int {
		if one.State != other.State {
			return cmp.Compare(one.State, other.State)
		}

		return cmp.Or(since(one).Compare(since(other)), cmp.Compare(one.Name, other.Name))
	})

	a.alerts = a.alerts[:min(len(a.alerts), maxAlerts)]
	a.problems = a.problems[:min(len(a.problems), maxProblems)]
}

// since is when an alert became active, or the end of time if nobody knows.
func since(one alert) time.Time {
	if one.ActiveSince == nil {
		return time.Unix(1<<40, 0)
	}

	return *one.ActiveSince
}

// sentAlert is an alert as the Alertmanager has it.
type sentAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    rest.Time         `json:"startsAt"`
	Status      struct {
		SilencedBy []string `json:"silencedBy"`
	} `json:"status"`
}

func (s *session) sentAlerts(ctx context.Context) ([]sentAlert, error) {
	var answer *[]sentAlert

	if err := s.get(ctx, "/api/alertmanager/grafana/api/v2/alerts", &answer); err != nil {
		return nil, err
	}

	if answer == nil {
		return nil, errNoData
	}

	return *answer, nil
}

// silences are the alerts that are silenced, by their alertKey.
type silences map[string]bool

// silences asks for what the rules do not say. Not knowing it costs a mark on the page alone.
func (s *session) silences(ctx context.Context, answer apiRules) silences {
	found := silences{}

	if !slices.ContainsFunc(answer.Data.Groups, func(group apiGroup) bool {
		return slices.ContainsFunc(group.Rules, apiRule.fires)
	}) {
		return found
	}

	sent, err := s.sentAlerts(ctx)
	if err != nil {
		return found
	}

	for _, one := range sent {
		if len(one.Status.SilencedBy) > 0 {
			found[alertKey(one.Labels[labelRule], one.Labels)] = true
		}
	}

	return found
}

// alertKey tells the alerts of all rules apart. An alert about a rule without a result has another
// name when it is sent, and some labels more.
func alertKey(rule string, labels map[string]string) string {
	labels = maps.Clone(labels)

	if name := labels[labelName]; labels["rulename"] != "" && (name == "DatasourceError" || name == "DatasourceNoData") {
		labels[labelName] = labels["rulename"]

		for _, added := range []string{"rulename", "datasource_uid", "ref_id"} {
			delete(labels, added)
		}
	}

	maps.DeleteFunc(labels, func(key, value string) bool { return value == "" || strings.HasPrefix(key, "__") })

	return rule + "\x00" + labelText(labels)
}

// fromAlertmanager knows of what fires alone: neither of the rules that do not, nor of those that
// wait.
func (s *session) fromAlertmanager(ctx context.Context) (alerting, error) {
	sent, err := s.sentAlerts(ctx)
	if err != nil {
		return alerting{}, err
	}

	var (
		found alerting
		rules = map[string]bool{}
	)

	for _, one := range sent {
		rule := one.Labels[labelRule]
		rules[cmp.Or(rule, one.Labels[labelName])] = true
		found.alerts = append(found.alerts, s.describe(described{
			state: stateFiring, rule: rule, since: one.StartsAt.Time, silenced: len(one.Status.SilencedBy) > 0,
			labels: one.Labels, annotations: one.Annotations,
		}))
	}

	firing := len(rules)
	found.firing = &firing
	found.sort()

	return found, nil
}
