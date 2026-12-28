package grafana

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// detailTimeout is for everything after the first answer.
	detailTimeout = 12 * time.Second

	// maxFound is how many dashboards are counted, and maxDashboards how many of them are kept.
	maxFound       = 1000
	maxDashboards  = 50
	maxDatasources = 100
	maxTags        = 10

	partAlerts      = "alerts"
	partDashboards  = "dashboards"
	partDatasources = "datasources"
)

// Poll reads the alerts, the dashboards and the numbers. What the token may not see is left out
// with a note, rather than an error.
func (d *Driver) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.PollResult{}, err
	}

	state, latency, err := s.health(ctx)
	if err != nil {
		return ports.PollResult{}, err
	}

	found, err := s.collect(ctx)
	if err != nil {
		return ports.PollResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return ports.PollResult{}, err
	}

	found.Summary.Version, found.Summary.Database = state.Version, state.Database

	raw, err := json.Marshal(found)
	if err != nil {
		return ports.PollResult{}, fmt.Errorf("encode snapshot: %w", err)
	}

	status, reason := assess(found)

	return ports.PollResult{
		Status: status, Reason: reason, LatencyMS: latency, Payload: raw, Samples: samples(found),
	}, nil
}

// collect asks for everything at once. Its error is a token that was refused, without which there
// is nothing to show.
func (s *session) collect(ctx context.Context) (payload, error) {
	ctx, cancel := rest.WithTimeout(ctx, detailTimeout)
	defer cancel()

	var (
		group                                           sync.WaitGroup
		known                                           alerting
		dashboards                                      []dashboard
		sources                                         []datasource
		queries                                         []reading
		dashboardsTotal, sourcesTotal                   int
		alertsErr, dashboardsErr, sourcesErr, queryErrs error
	)

	group.Go(func() { known, alertsErr = s.alerting(ctx) })
	group.Go(func() { dashboards, dashboardsTotal, dashboardsErr = s.dashboards(ctx) })
	group.Go(func() { sources, sourcesTotal, sourcesErr = s.datasources(ctx) })
	group.Go(func() { queries, queryErrs = s.readings(ctx) })
	group.Wait()

	found := payload{
		Alerts:      append([]alert{}, known.alerts...),
		Problems:    append([]ruleProblem{}, known.problems...),
		Queries:     append([]reading{}, queries...),
		Dashboards:  append([]dashboard{}, dashboards...),
		Datasources: append([]datasource{}, sources...),
		Notes:       []note{},
		Summary: summary{
			AlertsTotal: known.total, AlertsFiring: known.firing, AlertsPending: known.pending,
			AlertsNormal: known.normal, AlertsNoData: known.noData, AlertsError: known.failed,
			QueriesTotal: len(queries),
		},
	}

	for _, err := range []error{alertsErr, dashboardsErr, sourcesErr, queryErrs} {
		if rest.IsStatus(err, http.StatusUnauthorized) {
			return payload{}, refused(err)
		}
	}

	if dashboardsErr == nil {
		found.Summary.DashboardsCount = &dashboardsTotal
	}

	if sourcesErr == nil {
		found.Summary.DatasourcesCount = &sourcesTotal
	}

	for _, card := range queries {
		if card.Error != "" {
			found.Summary.QueriesFailed++
		}
	}

	for _, part := range []struct {
		name string
		err  error
	}{{partAlerts, alertsErr}, {partDashboards, dashboardsErr}, {partDatasources, sourcesErr}} {
		if part.err != nil {
			found.Notes = append(found.Notes, note{Part: part.name, Message: s.explain(part.err)})
		}
	}

	return found, nil
}

func (s *session) explain(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer in time"
	case rest.IsStatus(err, http.StatusForbidden):
		return "the service account may not read them"
	default:
		return s.clean(err.Error())
	}
}

func (s *session) dashboards(ctx context.Context) ([]dashboard, int, error) {
	query := url.Values{"type": {"dash-db"}, "limit": {fmt.Sprint(maxFound)}}
	if s.config.starredOnly {
		query.Set("starred", "true")
	}

	if s.config.dashboardTag != "" {
		query.Set("tag", s.config.dashboardTag)
	}

	var answer *[]struct {
		UID         string   `json:"uid"`
		Title       string   `json:"title"`
		FolderTitle string   `json:"folderTitle"`
		Tags        []string `json:"tags"`
		IsStarred   bool     `json:"isStarred"`
	}

	if err := s.get(ctx, "/api/search?"+query.Encode(), &answer); err != nil {
		return nil, 0, err
	}

	if answer == nil {
		return nil, 0, errNoData
	}

	found := make([]dashboard, 0, len(*answer))

	for _, one := range *answer {
		described := dashboard{
			UID: safeUID(one.UID), Title: cmp.Or(s.clean(one.Title), "Untitled"), Folder: s.clean(one.FolderTitle),
			Starred: one.IsStarred, Tags: []string{},
		}

		for _, tag := range one.Tags[:min(len(one.Tags), maxTags)] {
			described.Tags = append(described.Tags, s.clean(tag))
		}

		// Made here from the UID. The link in the answer begins with Grafana's own idea of its
		// path, and might lead anywhere.
		if described.UID != "" {
			described.URL = s.config.baseURL + "/d/" + described.UID
		}

		found = append(found, described)
	}

	slices.SortStableFunc(found, func(a, b dashboard) int {
		if a.Starred != b.Starred {
			if a.Starred {
				return -1
			}

			return 1
		}

		return cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})

	return found[:min(len(found), maxDashboards)], len(found), nil
}

func (s *session) datasources(ctx context.Context) ([]datasource, int, error) {
	var answer *[]struct {
		UID       string `json:"uid"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		IsDefault bool   `json:"isDefault"`
	}

	if err := s.get(ctx, "/api/datasources", &answer); err != nil {
		return nil, 0, err
	}

	if answer == nil {
		return nil, 0, errNoData
	}

	// Its address, user and options are nobody's business here.
	found := make([]datasource, 0, len(*answer))
	for _, one := range *answer {
		found = append(found, datasource{
			UID: s.clean(one.UID), Name: s.clean(one.Name), Type: s.clean(one.Type), IsDefault: one.IsDefault,
		})
	}

	slices.SortStableFunc(found, func(a, b datasource) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return found[:min(len(found), maxDatasources)], len(found), nil
}

// assess calls Grafana degraded while something fires, a query fails, or it does not say whether
// something fires.
func assess(found payload) (domain.Status, string) {
	var problems []string

	if found.Summary.Database != databaseOK {
		problems = append(problems, "its database is "+found.Summary.Database)
	}

	if firing := found.Summary.AlertsFiring; firing != nil && *firing > 0 {
		problems = append(problems, fmt.Sprintf("%s firing: %s", rest.Count(*firing, "alert"), rest.List(firingNames(found.Alerts))))
	}

	for _, note := range found.Notes {
		if note.Part == partAlerts {
			problems = append(problems, "the alerts cannot be read: "+note.Message)
		}
	}

	var failed []string

	for _, card := range found.Queries {
		if card.Error != "" {
			failed = append(failed, card.Title)
		}
	}

	if len(failed) > 0 {
		problems = append(problems, fmt.Sprintf("%s failed: %s", rest.Count(len(failed), "metric"), rest.List(failed)))
	}

	if len(problems) == 0 {
		return domain.StatusOK, ""
	}

	return domain.StatusDegraded, strings.Join(problems, "; ")
}

func firingNames(alerts []alert) []string {
	var names []string

	for _, one := range alerts {
		if one.State == stateFiring && !slices.Contains(names, one.Name) {
			names = append(names, one.Name)
		}
	}

	return names
}

func samples(found payload) []domain.MetricSample {
	var all []domain.MetricSample

	for _, count := range []struct {
		key   string
		value *int
	}{
		{"alerts_firing", found.Summary.AlertsFiring},
		{"alerts_pending", found.Summary.AlertsPending},
		{"alerts_total", found.Summary.AlertsTotal},
		{"dashboards_count", found.Summary.DashboardsCount},
		{"datasources_count", found.Summary.DatasourcesCount},
	} {
		// Nothing is not the same as zero.
		if count.value != nil {
			all = append(all, domain.MetricSample{Key: count.key, Value: float64(*count.value)})
		}
	}

	for _, card := range found.Queries {
		if card.Value != nil {
			all = append(all, domain.MetricSample{Key: "query." + card.ID, Value: *card.Value})
		}
	}

	return all
}

// SearchItems lists the dashboards, which open in Grafana, and what fires.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil || known.Dashboards == nil {
		return nil
	}

	page := "/grafana?connector=" + connector.ID.String()
	items := []domain.SearchItem{{
		Kind:     "grafana",
		Title:    connector.Name + " alerts and dashboards",
		Subtitle: "Page",
		URL:      page,
		Keywords: []string{"grafana", "metrics"},
	}}

	for _, one := range known.Dashboards {
		items = append(items, domain.SearchItem{
			Kind:     "dashboard",
			Title:    one.Title,
			Subtitle: strings.TrimPrefix(one.Folder+" · "+connector.Name, " · "),
			URL:      cmp.Or(one.URL, page),
			Keywords: append([]string{"grafana"}, one.Tags...),
		})
	}

	seen := map[string]bool{}

	for _, one := range known.Alerts {
		// One that fires for ten machines is still one to look at.
		if one.State != stateFiring || seen[one.RuleUID+"/"+one.Name] {
			continue
		}

		seen[one.RuleUID+"/"+one.Name] = true
		items = append(items, domain.SearchItem{
			Kind:     "alert",
			Title:    one.Name,
			Subtitle: strings.TrimSuffix("Firing · "+connector.Name+" · "+one.Summary, " · "),
			URL:      page + "&alert=" + url.QueryEscape(one.Name),
			Keywords: append([]string{"grafana", one.Folder}, labelValues(one.Labels)...),
		})
	}

	return items
}

func labelValues(labels map[string]string) []string {
	values := make([]string, 0, len(labels))
	for _, value := range labels {
		values = append(values, value)
	}

	return values
}
