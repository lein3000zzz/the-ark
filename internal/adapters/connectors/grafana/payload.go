package grafana

import "time"

// payload is a snapshot of Grafana. Its fields are what the pages read.
type payload struct {
	Summary summary `json:"summary"`
	Alerts  []alert `json:"alerts"`
	// Problems are the rules that could not be evaluated.
	Problems    []ruleProblem `json:"rule_problems"`
	Queries     []reading     `json:"queries"`
	Dashboards  []dashboard   `json:"dashboards"`
	Datasources []datasource  `json:"datasources"`
	// Notes say what could not be read, and why.
	Notes []note `json:"notes"`
}

// summary has nil for what is not known, which is not the same as none.
type summary struct {
	Version  string `json:"version"`
	Database string `json:"database"`

	// The numbers of alert rules by their state. One that fires may have several alerts.
	AlertsTotal   *int `json:"alerts_total"`
	AlertsFiring  *int `json:"alerts_firing"`
	AlertsPending *int `json:"alerts_pending"`
	AlertsNormal  *int `json:"alerts_normal"`
	AlertsNoData  *int `json:"alerts_nodata"`
	AlertsError   *int `json:"alerts_error"`

	DashboardsCount  *int `json:"dashboards_count"`
	DatasourcesCount *int `json:"datasources_count"`

	QueriesTotal  int `json:"queries_total"`
	QueriesFailed int `json:"queries_failed"`
}

type alert struct {
	Name string `json:"name"`
	// State is firing or pending.
	State string `json:"state"`
	// Reason is why it fires, if that is not its condition, such as nodata.
	Reason      string            `json:"reason"`
	Labels      map[string]string `json:"labels"`
	Summary     string            `json:"summary"`
	Folder      string            `json:"folder"`
	ActiveSince *time.Time        `json:"active_since"`
	Silenced    bool              `json:"silenced"`
	RuleUID     string            `json:"rule_uid"`
	RuleURL     string            `json:"rule_url"`
	SilenceURL  string            `json:"silence_url"`
}

type ruleProblem struct {
	Name string `json:"name"`
	// Health is error or nodata.
	Health  string `json:"health"`
	Message string `json:"message"`
	RuleURL string `json:"rule_url"`
}

// reading is what a query brought.
type reading struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Unit          string `json:"unit"`
	DatasourceUID string `json:"datasource_uid"`
	// Error is why it failed.
	Error string `json:"error"`
	// Value is the latest number of the first series, or nil when there is none that is recent.
	Value *float64   `json:"value"`
	At    *time.Time `json:"at"`
	// Series are the latest numbers of the first few series, by name.
	Series      []seriesValue `json:"series"`
	SeriesTotal int           `json:"series_total"`
	// Times and Values are the last hour of the first series, in seconds since 1970.
	Times  []int64    `json:"times"`
	Values []*float64 `json:"values"`
}

type seriesValue struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

type dashboard struct {
	UID     string   `json:"uid"`
	Title   string   `json:"title"`
	Folder  string   `json:"folder"`
	Tags    []string `json:"tags"`
	Starred bool     `json:"starred"`
	URL     string   `json:"url"`
}

type datasource struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	IsDefault bool   `json:"is_default"`
}

type note struct {
	// Part is alerts, dashboards or datasources.
	Part    string `json:"part"`
	Message string `json:"message"`
}
