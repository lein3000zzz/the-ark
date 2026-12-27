package cliproxy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// maxShown is how much of a key is shown at most, and shownPart that it is at most a quarter.
	maxShown  = 6
	shownPart = 4
	// minHidden keeps a key of a letter or two from tearing holes into every text.
	minHidden = 4
	// minToken is from how many characters on a word may be a credential.
	minToken = 20
)

var (
	// credential is what credentials look like: what follows Bearer or key=, what begins as many
	// keys do, and the three parts of a signed token.
	credential = regexp.MustCompile(`(?i)\bbearer\s+[^\s"',;]+` +
		`|\b(?:api[_-]?key|key|(?:access|refresh|id)?_?token|secret|password)["']?\s*[=:]\s*["']?[^\s"',;&]{6,}` +
		`|\b(?:sk|pk|rk|ghp|gho|ghu|ghs|glpat|xai|xox[a-z])[-_][A-Za-z0-9_-]{8,}` +
		`|\beyJ[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)*`)

	word = regexp.MustCompile(fmt.Sprintf(`[A-Za-z0-9_+/=-]{%d,}`, minToken))
)

// hider takes credentials out of texts, which are the ones it has and what looks like one.
type hider []string

// with returns a hider that knows of more.
func (h hider) with(secrets []string) hider {
	all := slices.Clone(h)

	for _, secret := range secrets {
		if len(secret) >= minHidden {
			all = append(all, secret)
		}
	}

	// The longest first, as one may be a part of another.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })

	return all
}

// name makes the name of a model fit for a snapshot. Some of them look as random as a key.
func (h hider) name(text string) string {
	return domain.CleanReason(credential.ReplaceAllString(rest.Hide(text, h), "[hidden]"))
}

// clean makes a text from the proxy fit for a snapshot. It may quote what a provider answered,
// which in turn may quote what it was sent.
func (h hider) clean(text string) string {
	return domain.CleanReason(word.ReplaceAllStringFunc(h.name(text), func(found string) string {
		if looksRandom(found) {
			return "[hidden]"
		}

		return found
	}))
}

// looksRandom tells a key from a long name: a key goes back and forth between letters and digits,
// or between large and small letters.
func looksRandom(text string) bool {
	changes := 0

	for i := 1; i < len(text); i++ {
		before, after := class(text[i-1]), class(text[i])
		// A large letter at the start of a word is nothing unusual.
		if before != 0 && after != 0 && before != after && (before != 'A' || after != 'a') {
			changes++
		}
	}

	return changes*6 >= len(text)
}

func class(char byte) byte {
	switch {
	case char >= 'a' && char <= 'z':
		return 'a'
	case char >= 'A' && char <= 'Z':
		return 'A'
	case char >= '0' && char <= '9':
		return '0'
	default:
		return 0
	}
}

// message reads the reason out of an answer that was passed on as it came.
func message(raw string) string {
	var body struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}

	if json.Unmarshal([]byte(raw), &body) != nil {
		return raw
	}

	if body.Message != "" {
		return body.Message
	}

	var text string
	if json.Unmarshal(body.Error, &text) == nil && text != "" {
		return text
	}

	var inner struct {
		Message string `json:"message"`
	}

	if json.Unmarshal(body.Error, &inner) == nil && inner.Message != "" {
		return inner.Message
	}

	return raw
}

// masks gives keys names that say which one is meant to those who know them, and nothing to
// others.
type masks map[string]int

// mask returns the first few characters. Of keys that begin alike, the later ones get a number.
func (m masks) mask(key string) string {
	runes := []rune(key)
	short := domain.CleanReason(string(runes[:min(maxShown, len(runes)/shownPart)])) + "…"
	m[short]++

	if m[short] > 1 {
		return fmt.Sprintf("%s (%d)", short, m[short])
	}

	return short
}

// isEndpoint says whether what requests were counted under is an address of the proxy: that is
// what it takes for those without a key.
func isEndpoint(name string) bool {
	method, path, ok := strings.Cut(name, " ")

	return ok && strings.HasPrefix(path, "/") && strings.ToUpper(method) == method && len(name) < 100
}
