package domain_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestAssertionsAreMadeReadyToStore(t *testing.T) {
	t.Parallel()

	limit := domain.MaxAssertedLatency

	for name, test := range map[string]struct{ given, want domain.ProbeAssertions }{
		"nothing":              {domain.ProbeAssertions{ExpectedStatuses: []int{}}, domain.ProbeAssertions{}},
		"statuses":             {domain.ProbeAssertions{ExpectedStatuses: []int{503, 200, 503, 599}}, domain.ProbeAssertions{ExpectedStatuses: []int{200, 503, 599}}},
		"exists unless said":   {domain.ProbeAssertions{JSONPath: " db.healthy "}, domain.ProbeAssertions{JSONPath: "db.healthy", JSONOp: domain.JSONExists}},
		"exists has no value":  {domain.ProbeAssertions{JSONPath: "a", JSONOp: domain.JSONExists, JSONValue: "x"}, domain.ProbeAssertions{JSONPath: "a", JSONOp: domain.JSONExists}},
		"a way without a path": {domain.ProbeAssertions{JSONOp: domain.JSONGt}, domain.ProbeAssertions{}},
		"a number":             {domain.ProbeAssertions{JSONPath: "a", JSONOp: domain.JSONGte, JSONValue: "-1.5e3"}, domain.ProbeAssertions{JSONPath: "a", JSONOp: domain.JSONGte, JSONValue: "-1.5e3"}},
		"text with spaces":     {domain.ProbeAssertions{BodyContains: " ok "}, domain.ProbeAssertions{BodyContains: " ok "}},
		"header and latency":   {domain.ProbeAssertions{HeaderName: " X-Role ", MaxLatencyMS: &limit}, domain.ProbeAssertions{HeaderName: "X-Role", MaxLatencyMS: &limit}},
	} {
		got, err := test.given.Normalize()
		require.NoError(t, err, name)
		assert.Equal(t, test.want, got, name)

		again, err := got.Normalize()
		require.NoError(t, err, name)
		assert.Equal(t, got, again, name)
	}

	given := []int{503, 200}
	_, err := domain.ProbeAssertions{ExpectedStatuses: given}.Normalize()
	require.NoError(t, err)
	assert.Equal(t, []int{503, 200}, given, "the caller's own list stays as it is")
}

func TestAssertionsThatMakeNoSense(t *testing.T) {
	t.Parallel()

	many := make([]int, domain.MaxExpectedStatuses+1)
	for i := range many {
		many[i] = 200 + i
	}

	none, long := 0, domain.MaxAssertedLatency+1

	for name, bad := range map[string]domain.ProbeAssertions{
		"status 199":              {ExpectedStatuses: []int{199}},
		"status 600":              {ExpectedStatuses: []int{200, 600}},
		"too many statuses":       {ExpectedStatuses: many},
		"long text":               {BodyContains: strings.Repeat("ä", domain.MaxAssertionText+1)},
		"text on two lines":       {BodyNotContains: "a\nb"},
		"a value without a path":  {JSONValue: "x"},
		"an empty step":           {JSONPath: "db..healthy"},
		"a dot at the end":        {JSONPath: "db."},
		"an unknown way":          {JSONPath: "a", JSONOp: "matches"},
		"more than a word":        {JSONPath: "a", JSONOp: domain.JSONGt, JSONValue: "many"},
		"less than nothing":       {JSONPath: "a", JSONOp: domain.JSONLt},
		"more than infinity":      {JSONPath: "a", JSONOp: domain.JSONLte, JSONValue: "inf"},
		"header text, no name":    {HeaderContains: "x"},
		"a name that is no name":  {HeaderName: "X Role:"},
		"an answer in no time":    {MaxLatencyMS: &none},
		"longer than it can take": {MaxLatencyMS: &long},
	} {
		var invalid *domain.InvalidError

		_, err := bad.Normalize()
		require.ErrorAs(t, err, &invalid, name)

		_, err = domain.Bookmark{Title: "x", URL: "https://example.com", ProbeAssertions: bad}.Normalize()
		require.ErrorAs(t, err, &invalid, name)
	}
}

func TestAssertionsAreCompared(t *testing.T) {
	t.Parallel()

	limit, same, other := 100, 100, 200

	assert.True(t, domain.ProbeAssertions{}.IsZero())
	assert.True(t, domain.ProbeAssertions{ExpectedStatuses: []int{}}.IsZero())
	assert.True(t, domain.ProbeAssertions{MaxLatencyMS: &limit}.Equal(domain.ProbeAssertions{MaxLatencyMS: &same}))
	assert.False(t, domain.ProbeAssertions{MaxLatencyMS: &limit}.Equal(domain.ProbeAssertions{MaxLatencyMS: &other}))

	for name, some := range map[string]domain.ProbeAssertions{
		"statuses": {ExpectedStatuses: []int{200}}, "text": {BodyContains: "x"}, "no text": {BodyNotContains: "x"},
		"path": {JSONPath: "x"}, "way": {JSONOp: domain.JSONEq}, "value": {JSONValue: "x"},
		"header": {HeaderName: "x"}, "value of a header": {HeaderContains: "x"}, "latency": {MaxLatencyMS: &limit},
	} {
		assert.False(t, some.IsZero(), name)
	}

	assert.False(t, domain.ProbeAssertions{ExpectedStatuses: []int{200}, HeaderName: "x", MaxLatencyMS: &limit}.NeedsBody())

	for _, some := range []domain.ProbeAssertions{{BodyContains: "x"}, {BodyNotContains: "x"}, {JSONPath: "x"}} {
		assert.True(t, some.NeedsBody())
	}
}
