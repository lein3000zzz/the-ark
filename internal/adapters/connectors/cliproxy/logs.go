package cliproxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxErrorLogs = 200
	// maxErrorLog is how much of a file is read, in bytes. It is more than is shown, to get to the
	// end of it.
	maxErrorLog = 16 * 1024 * 1024
)

// reader opens a session for reading what the proxy has written down, which may have any key in it
// that the proxy knows.
func (d *Driver) reader(ctx context.Context, cfg, secret json.RawMessage) (*session, error) {
	s, list, err := d.begin(ctx, cfg, secret)
	if err != nil {
		return nil, err
	}

	counts, err := s.fetchKeyCounts(ctx)
	if err != nil {
		counts = nil
	}

	s.learn(list.files, nil, counts)

	return s, nil
}

// isLoggingOff says whether the proxy has no log because it does not write one.
func isLoggingOff(err error) bool {
	var status *rest.StatusError

	return errors.As(err, &status) && status.Code == http.StatusBadRequest &&
		strings.Contains(strings.ToLower(status.Message), "logging to file")
}

// Logs reads the end of the log, or what came after a cursor.
func (d *Driver) Logs(ctx context.Context, cfg, secret json.RawMessage, query domain.ProxyLogQuery) (domain.ProxyLogs, error) {
	if err := query.Validate(); err != nil {
		return domain.ProxyLogs{}, err
	}

	s, err := d.reader(ctx, cfg, secret)
	if err != nil {
		return domain.ProxyLogs{}, err
	}

	var answer struct {
		Lines      []string `json:"lines"`
		NextCursor string   `json:"next-cursor"`
		Reset      bool     `json:"cursor-reset"`
	}

	values := url.Values{"limit": {strconv.Itoa(query.Limit)}}
	if query.Cursor != "" {
		values.Set("cursor", query.Cursor)
	}

	err = s.either(ctx, http.MethodGet, newManagementPath+"/observability/logs?"+values.Encode(),
		managementPath+"/logs?"+values.Encode(), nil, &answer)

	switch {
	case isLoggingOff(err):
		return domain.ProxyLogs{Lines: []string{}}, nil
	case err != nil:
		return domain.ProxyLogs{}, errors.New(s.explain(err))
	}

	// Versions without cursors do not go by the limit either.
	lines := answer.Lines[max(0, len(answer.Lines)-query.Limit):]
	found := domain.ProxyLogs{Enabled: true, Lines: make([]string, 0, len(lines)), Reset: answer.Reset}

	for _, line := range lines {
		found.Lines = append(found.Lines, s.hider.line(line))
	}

	// One that this side would not take back is of no use.
	if (domain.ProxyLogQuery{Cursor: answer.NextCursor, Limit: 1}).Validate() == nil {
		found.NextCursor = answer.NextCursor
	}

	return found, nil
}

// ErrorLogs lists the files about requests that failed. Those with a name that no such file has are
// left out, as they could not be read either.
func (d *Driver) ErrorLogs(ctx context.Context, cfg, secret json.RawMessage) ([]domain.ProxyErrorLog, error) {
	s, _, err := d.begin(ctx, cfg, secret)
	if err != nil {
		return nil, err
	}

	var answer struct {
		Files []struct {
			Name     string `json:"name"`
			Size     int64  `json:"size"`
			Modified int64  `json:"modified"`
		} `json:"files"`
	}

	err = s.either(ctx, http.MethodGet, newManagementPath+"/observability/logs/errors", managementPath+"/request-error-logs", nil, &answer)
	if err != nil {
		return nil, errors.New(s.explain(err))
	}

	found := []domain.ProxyErrorLog{}

	for _, file := range answer.Files {
		if domain.ValidProxyErrorLog(file.Name) && len(found) < maxErrorLogs {
			found = append(found, domain.ProxyErrorLog{Name: file.Name, Size: file.Size, ModifiedAt: time.Unix(file.Modified, 0).UTC()})
		}
	}

	return found, nil
}

// ErrorLog reads one of the files. How a request began and how it ended say the most, so what is
// too much is left out in between.
func (d *Driver) ErrorLog(ctx context.Context, cfg, secret json.RawMessage, name string) (domain.ProxyErrorText, error) {
	if !domain.ValidProxyErrorLog(name) {
		return domain.ProxyErrorText{}, domain.Invalid("this is not the name of an error log")
	}

	s, err := d.reader(ctx, cfg, secret)
	if err != nil {
		return domain.ProxyErrorText{}, err
	}

	var (
		text string
		more bool
	)

	for _, path := range []string{newManagementPath + "/observability/logs/errors/", managementPath + "/request-error-logs/"} {
		if text, more, err = s.client.Text(ctx, s.request(http.MethodGet, path+url.PathEscape(name)), maxErrorLog); !noRoute(err) {
			break
		}
	}

	if err != nil {
		return domain.ProxyErrorText{}, errors.New(s.explain(err))
	}

	if more {
		// The last word may be the first half of a key, which nothing would recognise.
		text = text[:max(strings.LastIndexAny(text, " \t\r\n\"',;&"), 0)]
	}

	text, shortened := s.hider.file(text, domain.MaxProxyLogText)

	return domain.ProxyErrorText{Name: name, Text: text, Truncated: more || shortened}, nil
}
