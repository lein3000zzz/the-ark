package domain

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits on what a probe expects.
const (
	MaxExpectedStatuses = 20
	MaxAssertionText    = 500
	MaxAssertedLatency  = 10_000

	// MaxAssertedBody is how much of an answer is read to look into it.
	MaxAssertedBody = 1 << 20
)

// JSONOp is how a value in an answer is compared.
type JSONOp string

// The ways to compare.
const (
	JSONExists JSONOp = "exists"
	JSONEq     JSONOp = "eq"
	JSONNeq    JSONOp = "neq"
	JSONGt     JSONOp = "gt"
	JSONGte    JSONOp = "gte"
	JSONLt     JSONOp = "lt"
	JSONLte    JSONOp = "lte"
)

func (o JSONOp) numeric() bool { return slices.Contains([]JSONOp{JSONGt, JSONGte, JSONLt, JSONLte}, o) }

// ProbeAssertions is what an HTTP probe expects of an answer, besides that there is one. What is empty
// is not looked at.
type ProbeAssertions struct {
	// ExpectedStatuses are the only ones that are fine. Without any, all below 400 are.
	ExpectedStatuses []int  `json:"expected_statuses,omitempty"`
	BodyContains     string `json:"body_contains,omitempty"`
	BodyNotContains  string `json:"body_not_contains,omitempty"`
	// JSONPath leads to a value: names and positions with dots in between, such as db.healthy or
	// checks.0.status.
	JSONPath       string `json:"json_path,omitempty"`
	JSONOp         JSONOp `json:"json_op,omitempty"`
	JSONValue      string `json:"json_value,omitempty"`
	HeaderName     string `json:"header_name,omitempty"`
	HeaderContains string `json:"header_contains,omitempty"`
	MaxLatencyMS   *int   `json:"max_latency_ms,omitempty"`
}

// IsZero says whether nothing is expected.
func (a ProbeAssertions) IsZero() bool { return a.Equal(ProbeAssertions{}) }

// NeedsBody says whether the body of an answer has to be read.
func (a ProbeAssertions) NeedsBody() bool {
	return a.BodyContains != "" || a.BodyNotContains != "" || a.JSONPath != ""
}

// Stays says whether it is an answer that leads elsewhere that is looked at, rather than where it leads.
func (a ProbeAssertions) Stays() bool {
	return strings.EqualFold(a.HeaderName, "Location") || slices.ContainsFunc(a.ExpectedStatuses, func(status int) bool {
		return status >= http.StatusMultipleChoices && status < http.StatusBadRequest
	})
}

// Equal says whether both expect the same.
func (a ProbeAssertions) Equal(b ProbeAssertions) bool {
	return slices.Equal(a.ExpectedStatuses, b.ExpectedStatuses) &&
		a.BodyContains == b.BodyContains && a.BodyNotContains == b.BodyNotContains &&
		a.JSONPath == b.JSONPath && a.JSONOp == b.JSONOp && a.JSONValue == b.JSONValue &&
		a.HeaderName == b.HeaderName && a.HeaderContains == b.HeaderContains &&
		(a.MaxLatencyMS == nil) == (b.MaxLatencyMS == nil) && (a.MaxLatencyMS == nil || *a.MaxLatencyMS == *b.MaxLatencyMS)
}

// Normalize returns the assertions ready to be stored, or says what is wrong with them.
func (a ProbeAssertions) Normalize() (ProbeAssertions, error) {
	statuses := slices.Clone(a.ExpectedStatuses)
	slices.Sort(statuses)

	if a.ExpectedStatuses = slices.Compact(statuses); len(a.ExpectedStatuses) == 0 {
		a.ExpectedStatuses = nil
	}

	if len(a.ExpectedStatuses) > MaxExpectedStatuses {
		return ProbeAssertions{}, Invalid("a probe can expect at most %d statuses", MaxExpectedStatuses)
	}

	for _, status := range a.ExpectedStatuses {
		if status < http.StatusOK || status > 599 {
			return ProbeAssertions{}, Invalid("an expected status must be from 200 to 599")
		}
	}

	a.JSONPath, a.HeaderName = strings.TrimSpace(a.JSONPath), strings.TrimSpace(a.HeaderName)

	for _, field := range []struct{ what, text string }{
		{"the text that the body must have", a.BodyContains}, {"the text that the body must not have", a.BodyNotContains},
		{"the JSON path", a.JSONPath}, {"the JSON value", a.JSONValue},
		{"the name of the header", a.HeaderName}, {"the text that the header must have", a.HeaderContains},
	} {
		if utf8.RuneCountInString(field.text) > MaxAssertionText || !cleanLine(field.text) {
			return ProbeAssertions{}, Invalid("%s must be at most %d characters, on one line", field.what, MaxAssertionText)
		}
	}

	if err := a.normalizeJSON(); err != nil {
		return ProbeAssertions{}, err
	}

	if a.HeaderName == "" && a.HeaderContains != "" {
		return ProbeAssertions{}, Invalid("name the header that must have this text")
	}

	if strings.ContainsFunc(a.HeaderName, func(r rune) bool { return !headerRune(r) }) {
		return ProbeAssertions{}, Invalid("the name of a header has only letters, digits and dashes in it")
	}

	if a.MaxLatencyMS != nil && (*a.MaxLatencyMS < 1 || *a.MaxLatencyMS > MaxAssertedLatency) {
		return ProbeAssertions{}, Invalid("the longest latency must be from 1 to %d ms", MaxAssertedLatency)
	}

	return a, nil
}

func (a *ProbeAssertions) normalizeJSON() error {
	if a.JSONPath == "" {
		if a.JSONValue != "" {
			return Invalid("a JSON value needs a path to compare it with")
		}

		a.JSONOp = ""

		return nil
	}

	if slices.Contains(strings.Split(a.JSONPath, "."), "") {
		return Invalid("the JSON path must be names with dots in between, such as db.healthy")
	}

	switch a.JSONOp {
	case "", JSONExists:
		a.JSONOp, a.JSONValue = JSONExists, ""
	case JSONEq, JSONNeq:
	case JSONGt, JSONGte, JSONLt, JSONLte:
	default:
		return Invalid("the JSON comparison must be one of exists, eq, neq, gt, gte, lt and lte")
	}

	if a.JSONOp.numeric() {
		if number, err := strconv.ParseFloat(strings.TrimSpace(a.JSONValue), 64); err != nil || !finite(number) {
			return Invalid("the JSON comparison %s needs a number", a.JSONOp)
		}
	}

	return nil
}

func headerRune(r rune) bool {
	return r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}
