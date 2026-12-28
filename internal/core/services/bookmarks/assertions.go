package bookmarks

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// maxQuoted is how many characters of a value are in the reason why it is not the expected one.
	maxQuoted = 60

	bodyTooLong = "response body exceeded 1 MiB limit"
)

// comparisons say what was expected of a value in an answer.
var comparisons = map[domain.JSONOp]string{
	domain.JSONEq:  "",
	domain.JSONNeq: "anything but ",
	domain.JSONGt:  "more than ",
	domain.JSONGte: "at least ",
	domain.JSONLt:  "less than ",
	domain.JSONLte: "at most ",
}

// answer is what a service said.
type answer struct {
	status    int
	latencyMS int
	header    http.Header
	// body is nil unless something is expected of it. Of one that is tooLong nothing is looked at.
	body    []byte
	tooLong bool
}

// readBody reads as much as may be looked into, and says whether there is more.
func readBody(body io.Reader) (read []byte, tooLong bool, err error) {
	read, err = io.ReadAll(io.LimitReader(body, domain.MaxAssertedBody+1))
	if err != nil {
		return nil, false, err
	}

	if len(read) > domain.MaxAssertedBody {
		return nil, true, nil
	}

	return read, false, nil
}

// unexpected lists everything about an answer that is not as it should be, always in the same order.
func unexpected(got answer, want domain.ProbeAssertions) []string {
	failures := []string{
		checkStatus(got.status, want.ExpectedStatuses),
		checkLatency(got.latencyMS, want.MaxLatencyMS),
		checkHeader(got.header, want.HeaderName, want.HeaderContains),
	}

	if want.NeedsBody() {
		if got.tooLong {
			failures = append(failures, bodyTooLong)
		} else {
			failures = append(failures, checkBody(got.body, want)...)
		}
	}

	return slices.DeleteFunc(failures, func(failure string) bool { return failure == "" })
}

func checkStatus(status int, expected []int) string {
	answered := strings.TrimSpace(fmt.Sprintf("answered %d %s", status, http.StatusText(status)))

	if len(expected) == 0 {
		if status < http.StatusBadRequest {
			return ""
		}

		return answered
	}

	if slices.Contains(expected, status) {
		return ""
	}

	codes := make([]string, len(expected))
	for i, code := range expected {
		codes[i] = strconv.Itoa(code)
	}

	return answered + ", expected " + strings.Join(codes, ", ")
}

func checkLatency(took int, longest *int) string {
	if longest == nil || took <= *longest {
		return ""
	}

	return fmt.Sprintf("took %d ms, expected at most %d ms", took, *longest)
}

// checkHeader does not repeat what the header has instead, which may be a cookie.
func checkHeader(header http.Header, name, text string) string {
	if name == "" {
		return ""
	}

	values := header.Values(name)

	if len(values) == 0 {
		return fmt.Sprintf("header %s is missing", cut(name))
	}

	if slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, text) }) {
		return ""
	}

	return fmt.Sprintf("header %s does not contain %s", cut(name), quoted(text))
}

func checkBody(body []byte, want domain.ProbeAssertions) []string {
	var failures []string

	if want.BodyContains != "" && !bytes.Contains(body, []byte(want.BodyContains)) {
		failures = append(failures, "body does not contain "+quoted(want.BodyContains))
	}

	if want.BodyNotContains != "" && bytes.Contains(body, []byte(want.BodyNotContains)) {
		failures = append(failures, "body contains "+quoted(want.BodyNotContains))
	}

	if want.JSONPath != "" {
		failures = append(failures, checkJSON(body, want))
	}

	return failures
}

func checkJSON(body []byte, want domain.ProbeAssertions) string {
	document, err := decode(body)
	if err != nil {
		return "body is not JSON"
	}

	name, op := "JSON value "+cut(want.JSONPath), cmp.Or(want.JSONOp, domain.JSONExists)

	value, found := lookUp(document, want.JSONPath)
	if !found {
		return name + " is missing"
	}

	if op == domain.JSONExists {
		if value == nil {
			return name + " is null"
		}

		return ""
	}

	text, number, ok := scalar(value)
	if !ok {
		return name + " is an object or an array, which cannot be compared"
	}

	if holds(op, text, number, want.JSONValue) {
		return ""
	}

	switch op {
	case domain.JSONGt, domain.JSONGte, domain.JSONLt, domain.JSONLte:
		if !number {
			if _, is := value.(string); is {
				text = "the text " + quoted(text)
			}

			return fmt.Sprintf("%s is %s, which is not a number", name, text)
		}
	default:
	}

	return fmt.Sprintf("%s is %s, expected %s%s", name, quoted(text), comparisons[op], quoted(want.JSONValue))
}

// decode reads one JSON document, with its numbers as they are written.
func decode(body []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	var document any
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode body: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("there is more after the document")
	}

	return document, nil
}

// lookUp follows a path of names and positions.
func lookUp(value any, path string) (any, bool) {
	for step := range strings.SplitSeq(path, ".") {
		switch parent := value.(type) {
		case map[string]any:
			child, ok := parent[step]
			if !ok {
				return nil, false
			}

			value = child
		case []any:
			// Unsigned, as nothing is counted from the end.
			position, err := strconv.ParseUint(step, 10, 32)
			if err != nil || position >= uint64(len(parent)) {
				return nil, false
			}

			value = parent[position]
		default:
			return nil, false
		}
	}

	return value, true
}

// scalar returns a value as text, and whether it is a number. It is not ok for an object or an array.
func scalar(value any) (text string, number, ok bool) {
	switch value := value.(type) {
	case nil:
		return "null", false, true
	case bool:
		return strconv.FormatBool(value), false, true
	case string:
		return value, false, true
	case json.Number:
		return value.String(), true, true
	default:
		return "", false, false
	}
}

// holds compares numbers as such, and all else as text, which is neither more nor less than another.
func holds(op domain.JSONOp, text string, number bool, want string) bool {
	order, numbers := 0, false
	if number {
		order, numbers = compareNumbers(text, want)
	}

	same := text == want
	if numbers {
		same = order == 0
	}

	switch op {
	case domain.JSONEq:
		return same
	case domain.JSONNeq:
		return !same
	case domain.JSONGt:
		return numbers && order > 0
	case domain.JSONGte:
		return numbers && order >= 0
	case domain.JSONLt:
		return numbers && order < 0
	case domain.JSONLte:
		return numbers && order <= 0
	default:
		return false
	}
}

// compareNumbers is not ok unless both are numbers.
func compareNumbers(a, b string) (order int, ok bool) {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)

	// Whole numbers, such as IDs, can have more digits than a float keeps.
	wholeA, errA := strconv.ParseInt(a, 10, 64)
	wholeB, errB := strconv.ParseInt(b, 10, 64)

	if errA == nil && errB == nil {
		return cmp.Compare(wholeA, wholeB), true
	}

	floatA, errA := strconv.ParseFloat(a, 64)
	floatB, errB := strconv.ParseFloat(b, 64)

	return cmp.Compare(floatA, floatB), errA == nil && errB == nil
}

func quoted(text string) string { return strconv.Quote(cut(text)) }

func cut(text string) string {
	if letters := []rune(text); len(letters) > maxQuoted {
		return string(letters[:maxQuoted]) + "…"
	}

	return text
}
