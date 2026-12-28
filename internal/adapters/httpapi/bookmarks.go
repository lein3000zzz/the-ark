package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
)

const bookmarksPath = basePath + "/bookmarks"

var bookmarksTag = []string{"Bookmarks"}

// ProbeSettings is how a bookmark's service is looked after.
type ProbeSettings struct {
	Type          string `json:"type" enum:"none,http,tcp"`
	Target        string `json:"target,omitempty" maxLength:"2048" doc:"An address for http, host:port for tcp. Empty is the bookmark's own address"`
	IntervalSec   int    `json:"interval_sec,omitempty" minimum:"10" maximum:"86400" default:"60"`
	TLSSkipVerify bool   `json:"tls_skip_verify,omitempty" doc:"Accept any certificate"`
}

// ProbeAssertions is what an HTTP probe expects of an answer. What is left out is not looked at.
type ProbeAssertions struct {
	ExpectedStatuses []int  `json:"expected_statuses,omitempty" nullable:"false" maxItems:"20" doc:"The only statuses that are fine, each from 200 to 599. Without any, all below 400 are"`
	BodyContains     string `json:"body_contains,omitempty" maxLength:"500" doc:"The body has this text in it. Bodies of more than 1 MiB fail"`
	BodyNotContains  string `json:"body_not_contains,omitempty" maxLength:"500" doc:"The body does not have this text in it"`
	JSONPath         string `json:"json_path,omitempty" maxLength:"500" example:"checks.0.status" doc:"Leads to a value in a JSON body: names and positions with dots in between"`
	JSONOp           string `json:"json_op,omitempty" enum:"exists,eq,neq,gt,gte,lt,lte" doc:"How the value is compared, which is exists unless set"`
	JSONValue        string `json:"json_value,omitempty" maxLength:"500" doc:"What the value is compared with. It has to be a number for gt, gte, lt and lte"`
	HeaderName       string `json:"header_name,omitempty" maxLength:"500" doc:"The answer has this header"`
	HeaderContains   string `json:"header_contains,omitempty" maxLength:"500" doc:"The header has this text in it"`
	MaxLatencyMS     *int   `json:"max_latency_ms,omitempty" minimum:"1" maximum:"10000" doc:"The longest that the answer may take to begin"`
}

func (a ProbeAssertions) assertions() domain.ProbeAssertions {
	return domain.ProbeAssertions{
		ExpectedStatuses: a.ExpectedStatuses,
		BodyContains:     a.BodyContains,
		BodyNotContains:  a.BodyNotContains,
		JSONPath:         a.JSONPath,
		JSONOp:           domain.JSONOp(a.JSONOp),
		JSONValue:        a.JSONValue,
		HeaderName:       a.HeaderName,
		HeaderContains:   a.HeaderContains,
		MaxLatencyMS:     a.MaxLatencyMS,
	}
}

func assertionsBody(assertions domain.ProbeAssertions) ProbeAssertions {
	return ProbeAssertions{
		ExpectedStatuses: assertions.ExpectedStatuses,
		BodyContains:     assertions.BodyContains,
		BodyNotContains:  assertions.BodyNotContains,
		JSONPath:         assertions.JSONPath,
		JSONOp:           string(assertions.JSONOp),
		JSONValue:        assertions.JSONValue,
		HeaderName:       assertions.HeaderName,
		HeaderContains:   assertions.HeaderContains,
		MaxLatencyMS:     assertions.MaxLatencyMS,
	}
}

// BookmarkRequest is a bookmark as it is entered.
type BookmarkRequest struct {
	GroupName   string         `json:"group_name,omitempty" maxLength:"100" doc:"Empty is Services"`
	Title       string         `json:"title" minLength:"1" maxLength:"100"`
	URL         string         `json:"url" maxLength:"2048" example:"https://nas.example.com" doc:"Starts with http:// or https://"`
	Description string         `json:"description,omitempty" maxLength:"500"`
	Icon        string         `json:"icon,omitempty" maxLength:"2048" doc:"An emoji, a few letters, or the address of a picture"`
	Probe       *ProbeSettings `json:"probe,omitempty"`

	ProbeAssertions *ProbeAssertions `json:"probe_assertions,omitempty" doc:"What an HTTP probe expects of an answer. If it is missing, an update keeps what is saved. An empty object clears it"`
}

func (r BookmarkRequest) bookmark(id uuid.UUID) domain.Bookmark {
	bookmark := domain.Bookmark{
		ID: id, Group: r.GroupName, Title: r.Title, URL: r.URL, Description: r.Description, Icon: r.Icon,
	}

	if r.Probe != nil {
		bookmark.Probe = domain.Probe{
			Type:          domain.ProbeType(r.Probe.Type),
			Target:        r.Probe.Target,
			IntervalSec:   r.Probe.IntervalSec,
			TLSSkipVerify: r.Probe.TLSSkipVerify,
		}
	}

	if r.ProbeAssertions != nil {
		bookmark.ProbeAssertions = r.ProbeAssertions.assertions()
	}

	return bookmark
}

// ProbeBody is how one probe went.
type ProbeBody struct {
	Status       string     `json:"status" enum:"ok,degraded,error"`
	LatencyMS    *int       `json:"latency_ms" doc:"Null when there was no answer"`
	HTTPStatus   int        `json:"http_status,omitempty"`
	TLSExpiresAt *time.Time `json:"tls_expires_at,omitempty" doc:"When the certificate of the service ends, if it showed one"`
	Reason       string     `json:"reason,omitempty" doc:"Why the status is not ok"`
	CheckedAt    time.Time  `json:"checked_at"`

	AssertionsPassed *bool  `json:"assertions_passed,omitempty" doc:"Whether the answer was as expected. Missing when nothing was expected of it"`
	AssertionError   string `json:"assertion_error,omitempty" doc:"What was not as expected"`
}

// ProbePoint is a probe in short, for a small chart.
type ProbePoint struct {
	At        time.Time `json:"at"`
	LatencyMS *int      `json:"latency_ms"`
}

// BookmarkBody is a bookmark and how its service is doing.
type BookmarkBody struct {
	ID          uuid.UUID     `json:"id" format:"uuid"`
	GroupName   string        `json:"group_name"`
	Title       string        `json:"title"`
	URL         string        `json:"url"`
	Description string        `json:"description"`
	Icon        string        `json:"icon"`
	Probe       ProbeSettings `json:"probe"`
	Last        *ProbeBody    `json:"last,omitempty" doc:"The latest probe, once there is one"`
	Recent      []ProbePoint  `json:"recent" nullable:"false" doc:"The last few probes, the oldest first"`
	UptimePct   *float64      `json:"uptime_24h_pct,omitempty" minimum:"0" maximum:"100" doc:"How much of the last 24 hours the service was up. Missing when it was not looked at"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`

	ProbeAssertions ProbeAssertions `json:"probe_assertions" doc:"What an HTTP probe expects of an answer, which is empty for nothing"`
}

type bookmarkOutput struct{ Body BookmarkBody }

// BookmarkList is the bookmarks in their order.
type BookmarkList struct {
	Bookmarks []BookmarkBody `json:"bookmarks" nullable:"false"`
}

type bookmarksOutput struct{ Body BookmarkList }

// BookmarkPlace is where a bookmark goes.
type BookmarkPlace struct {
	ID        uuid.UUID `json:"id" format:"uuid"`
	GroupName *string   `json:"group_name,omitempty" maxLength:"100" doc:"The group it moves to"`
}

// BookmarkOrder is the bookmarks in their new order.
type BookmarkOrder struct {
	Items []BookmarkPlace `json:"items" nullable:"false" maxItems:"500" doc:"Those left out follow in the order they had"`
}

type probeOutput struct{ Body ProbeBody }

type historyInput struct {
	ID    uuid.UUID `path:"id" format:"uuid"`
	Range string    `query:"range" enum:"1h,24h,7d,30d" default:"24h"`
}

// HistorySeries is one metric over time.
type HistorySeries struct {
	Key string     `json:"key" example:"latency_ms"`
	Avg []*float64 `json:"avg" nullable:"false" doc:"One value for each of the times, null where there was none"`
	Min []*float64 `json:"min" nullable:"false"`
	Max []*float64 `json:"max" nullable:"false"`
}

// HistoryBody is metrics over time, in columns.
type HistoryBody struct {
	Range   string          `json:"range" enum:"1h,24h,7d,30d"`
	StepSec int             `json:"step_sec" doc:"The seconds each value stands for, or 0 when it is a single measurement"`
	Times   []int64         `json:"times" nullable:"false" doc:"Seconds since 1970"`
	Series  []HistorySeries `json:"series" nullable:"false"`
}

type historyOutput struct{ Body HistoryBody }

func (h *handlers) registerBookmarks() {
	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-bookmarks",
		Method:      http.MethodGet,
		Path:        bookmarksPath,
		Summary:     "The bookmarks",
		Tags:        bookmarksTag,
	}), h.listBookmarks)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "create-bookmark",
		Method:        http.MethodPost,
		Path:          bookmarksPath,
		Summary:       "Add a bookmark",
		Tags:          bookmarksTag,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnprocessableEntity},
	}), h.createBookmark)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "reorder-bookmarks",
		Method:        http.MethodPost,
		Path:          bookmarksPath + "/reorder",
		Summary:       "Put the bookmarks in another order",
		Description:   "All of it or nothing.",
		Tags:          bookmarksTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.reorderBookmarks)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-bookmark",
		Method:      http.MethodPut,
		Path:        bookmarksPath + "/{id}",
		Summary:     "Replace a bookmark",
		Tags:        bookmarksTag,
		Errors:      []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}), h.updateBookmark)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "delete-bookmark",
		Method:        http.MethodDelete,
		Path:          bookmarksPath + "/{id}",
		Summary:       "Remove a bookmark and its probes",
		Tags:          bookmarksTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.deleteBookmark)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "probe-bookmark",
		Method:      http.MethodPost,
		Path:        bookmarksPath + "/{id}/probe",
		Summary:     "Look now whether a bookmark's service is up",
		Description: "Answers 200 whether or not it is, and says which.",
		Tags:        bookmarksTag,
		Errors:      []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity},
	}), h.probeBookmark)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-bookmark-history",
		Method:      http.MethodGet,
		Path:        bookmarksPath + "/{id}/history",
		Summary:     "How a bookmark's service has been doing",
		Description: "Up to a day from single probes, further back by the hour.",
		Tags:        bookmarksTag,
		Errors:      []int{http.StatusNotFound},
	}), h.bookmarkHistory)
}

func probeBody(snapshot domain.Snapshot) ProbeBody {
	result := bookmarks.ResultOf(snapshot)

	return ProbeBody{
		Status:       string(result.Status),
		LatencyMS:    result.LatencyMS,
		HTTPStatus:   result.HTTPStatus,
		TLSExpiresAt: result.TLSExpiresAt,
		Reason:       result.Reason,
		CheckedAt:    snapshot.RecordedAt,

		AssertionsPassed: result.AssertionsPassed,
		AssertionError:   result.AssertionError,
	}
}

func bookmarkBody(entry bookmarks.Entry) BookmarkBody {
	body := BookmarkBody{
		ID:          entry.ID,
		GroupName:   entry.Group,
		Title:       entry.Title,
		URL:         entry.URL,
		Description: entry.Description,
		Icon:        entry.Icon,
		Probe: ProbeSettings{
			Type:          string(entry.Probe.Type),
			Target:        entry.Probe.Target,
			IntervalSec:   entry.Probe.IntervalSec,
			TLSSkipVerify: entry.Probe.TLSSkipVerify,
		},
		Recent:    make([]ProbePoint, len(entry.Recent)),
		UptimePct: entry.UptimePct,
		CreatedAt: entry.CreatedAt,
		UpdatedAt: entry.UpdatedAt,

		ProbeAssertions: assertionsBody(entry.ProbeAssertions),
	}

	if entry.Last != nil {
		last := probeBody(*entry.Last)
		body.Last = &last
	}

	for i, snapshot := range entry.Recent {
		body.Recent[i] = ProbePoint{At: snapshot.RecordedAt, LatencyMS: snapshot.LatencyMS}
	}

	return body
}

func historyBody(history domain.History) HistoryBody {
	body := HistoryBody{
		Range:   string(history.Range),
		StepSec: int(history.Step.Seconds()),
		Times:   make([]int64, len(history.Times)),
		Series:  make([]HistorySeries, len(history.Series)),
	}

	for i, at := range history.Times {
		body.Times[i] = at.Unix()
	}

	for i, series := range history.Series {
		body.Series[i] = HistorySeries(series)
	}

	return body
}

func (h *handlers) listBookmarks(ctx context.Context, _ *struct{}) (*bookmarksOutput, error) {
	entries, err := h.Bookmarks.List(ctx)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &bookmarksOutput{Body: BookmarkList{Bookmarks: make([]BookmarkBody, len(entries))}}
	for i, entry := range entries {
		out.Body.Bookmarks[i] = bookmarkBody(entry)
	}

	return out, nil
}

func (h *handlers) createBookmark(
	ctx context.Context, in *struct{ Body BookmarkRequest },
) (*bookmarkOutput, error) {
	entry, err := h.Bookmarks.Create(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.bookmark(uuid.Nil))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &bookmarkOutput{Body: bookmarkBody(entry)}, nil
}

func (h *handlers) updateBookmark(ctx context.Context, in *struct {
	ID   uuid.UUID `path:"id" format:"uuid"`
	Body BookmarkRequest
},
) (*bookmarkOutput, error) {
	update := h.Bookmarks.Update
	if in.Body.ProbeAssertions == nil {
		// Whoever does not know of them must not clear them.
		update = h.Bookmarks.UpdateKeepingAssertions
	}

	entry, err := update(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.Body.bookmark(in.ID))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &bookmarkOutput{Body: bookmarkBody(entry)}, nil
}

func (h *handlers) deleteBookmark(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Bookmarks.Delete(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) reorderBookmarks(ctx context.Context, in *struct{ Body BookmarkOrder }) (*struct{}, error) {
	places := make([]domain.BookmarkPlace, len(in.Body.Items))
	for i, item := range in.Body.Items {
		places[i] = domain.BookmarkPlace{ID: item.ID, Group: item.GroupName}
	}

	if err := h.Bookmarks.Reorder(ctx, places); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) probeBookmark(ctx context.Context, in *idInput) (*probeOutput, error) {
	snapshot, err := h.Bookmarks.ProbeNow(ctx, in.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &probeOutput{Body: probeBody(snapshot)}, nil
}

func (h *handlers) bookmarkHistory(ctx context.Context, in *historyInput) (*historyOutput, error) {
	history, err := h.Bookmarks.History(ctx, in.ID, domain.HistoryRange(in.Range))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &historyOutput{Body: historyBody(history)}, nil
}
