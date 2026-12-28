// Package updaterclient asks the updater, which runs beside the API, to update this
// installation.
package updaterclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
)

const (
	// A page waits for the status, so it must not take long.
	statusTimeout = 2 * time.Second
	// applyTimeout is longer than the updater takes to start an update, and under the API's own
	// limit on a response.
	applyTimeout = 25 * time.Second
)

var _ ports.Updater = (*Client)(nil)

// Client asks one updater.
type Client struct {
	url, token string
	client     *rest.Client
}

// New returns a Client. Without a token there is no updater to ask.
func New(url, token string) *Client {
	return &Client{url: url, token: token, client: rest.NewClient(nil, false)}
}

// Configured says whether there is a token.
func (c *Client) Configured() bool { return c.token != "" }

// Status returns the latest update.
func (c *Client) Status(ctx context.Context) (domain.UpdateJob, error) {
	return c.ask(ctx, statusTimeout, http.MethodGet, protocol.PathStatus, nil)
}

// Apply starts an update.
func (c *Client) Apply(ctx context.Context, version string) (domain.UpdateJob, error) {
	return c.ask(ctx, applyTimeout, http.MethodPost, protocol.PathApply, protocol.ApplyRequest{Version: version})
}

func (c *Client) ask(ctx context.Context, timeout time.Duration, method, path string, body any) (domain.UpdateJob, error) {
	if !c.Configured() {
		return domain.UpdateJob{}, domain.ErrNoUpdater
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var status protocol.Status

	err := c.client.Do(ctx, rest.Request{
		Method: method, URL: c.url + path, Authorization: "Bearer " + c.token, Secrets: []string{c.token}, JSON: body,
	}, &status)
	if err != nil {
		return domain.UpdateJob{}, c.explain(err)
	}

	return job(status)
}

func (c *Client) explain(err error) error {
	var status *rest.StatusError

	switch {
	case rest.IsStatus(err, http.StatusConflict):
		return domain.ErrUpdating
	case rest.IsStatus(err, http.StatusUnauthorized):
		return fmt.Errorf("%w: it refuses the token, so ARK_UPDATER_TOKEN is not the same for both", domain.ErrUpdaterFailed)
	case errors.As(err, &status) && status.Message != "":
		return fmt.Errorf("%w: %s", domain.ErrUpdaterFailed, status.Message)
	case errors.As(err, &status):
		return fmt.Errorf("%w: it %w", domain.ErrUpdaterFailed, err)
	default:
		return fmt.Errorf("%w: it does not answer at %s, so check that the updater profile is started", domain.ErrUpdaterFailed, c.url)
	}
}

func job(status protocol.Status) (domain.UpdateJob, error) {
	state := domain.UpdateState(status.State)
	if state != domain.UpdateIdle && state != domain.UpdateRunning && !state.Ended() {
		return domain.UpdateJob{}, fmt.Errorf("%w: its answer makes no sense, so check ARK_UPDATER_URL", domain.ErrUpdaterFailed)
	}

	return domain.UpdateJob{
		State:           state,
		TargetVersion:   status.TargetVersion,
		PreviousVersion: status.PreviousVersion,
		StartedAt:       status.StartedAt,
		FinishedAt:      status.FinishedAt,
		Message:         status.Message,
		LogTail:         status.LogTail,
	}, nil
}
