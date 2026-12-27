package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	healthPath  = basePath + "/health"
	healthRoute = http.MethodGet + " " + healthPath
	metaPath    = basePath + "/meta"

	noStore = "no-store"
)

// DatabaseHealth is the database's part of the health report.
type DatabaseHealth struct {
	Status    string  `json:"status" enum:"up,down" doc:"Whether the database answers"`
	LatencyMS float64 `json:"latencyMs" minimum:"0" doc:"How long the check took, in milliseconds"`
}

// HealthReport is the body of the health endpoint, for 200 and 503 alike.
type HealthReport struct {
	Status    string         `json:"status" enum:"ok,degraded" doc:"ok when everything works"`
	Database  DatabaseHealth `json:"database"`
	Timestamp time.Time      `json:"timestamp" doc:"When this was checked"`
}

type healthOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         HealthReport
}

// AuthMeta is what a client needs to know before anyone signs in.
type AuthMeta struct {
	Enabled bool   `json:"enabled" doc:"Whether this installation asks people to sign in"`
	Setup   string `json:"setup" enum:"pending,complete" doc:"How far the first-run setup got"`
}

// MetaReport is the body of the metadata endpoint.
type MetaReport struct {
	Name      string   `json:"name" example:"The Ark"`
	Version   string   `json:"version" example:"0.1.0"`
	Commit    string   `json:"commit"`
	PublicURL string   `json:"publicUrl" format:"uri" example:"https://ark.example.com"`
	Auth      AuthMeta `json:"auth"`

	SetupRequired  bool `json:"setup_required" doc:"Whether the first account has yet to be created"`
	MailConfigured bool `json:"mail_configured" doc:"Whether sign-in codes can be mailed"`
}

type metaOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MetaReport
}

func (h *handlers) registerSystem() {
	report := h.api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[HealthReport](), true, "")

	huma.Register(h.api, huma.Operation{
		OperationID: "get-health",
		Method:      http.MethodGet,
		Path:        healthPath,
		Summary:     "Health",
		Description: "Checks the application and its database. Answers 503, with the same body, when something is down.",
		Tags:        []string{"System"},
		Responses: map[string]*huma.Response{
			"503": {
				Description: "Degraded",
				Content:     map[string]*huma.MediaType{"application/json": {Schema: report}},
			},
		},
	}, func(ctx context.Context, _ *struct{}) (*healthOutput, error) {
		health := h.System.Health(ctx)

		status := http.StatusOK
		if health.Status != domain.HealthOK {
			status = http.StatusServiceUnavailable
		}

		return &healthOutput{
			Status:       status,
			CacheControl: noStore,
			Body: HealthReport{
				Status: string(health.Status),
				Database: DatabaseHealth{
					Status:    string(health.Database.Status),
					LatencyMS: float64(health.Database.Latency.Microseconds()) / 1000,
				},
				Timestamp: health.CheckedAt,
			},
		}, nil
	})

	huma.Register(h.api, huma.Operation{
		OperationID: "get-meta",
		Method:      http.MethodGet,
		Path:        metaPath,
		Summary:     "Installation metadata",
		Description: "Says what is running and whether it is set up.",
		Tags:        []string{"System"},
		Errors:      []int{http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *struct{}) (*metaOutput, error) {
		meta, err := h.System.Meta(ctx)
		if err != nil {
			h.log.Warn(ctx, "cannot describe the installation", logging.Err(err))

			return nil, huma.Error503ServiceUnavailable("The database does not answer.")
		}

		return &metaOutput{
			CacheControl: noStore,
			Body: MetaReport{
				Name:      meta.Name,
				Version:   meta.Version,
				Commit:    meta.Commit,
				PublicURL: meta.PublicURL,
				Auth:      AuthMeta{Enabled: true, Setup: string(meta.Setup)},

				SetupRequired:  meta.Setup == domain.SetupPending,
				MailConfigured: meta.MailConfigured,
			},
		}, nil
	})
}
