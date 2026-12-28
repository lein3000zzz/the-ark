package webhook

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	hidden = "[hidden]"

	// minHidden keeps a part that says nothing, such as a path of one letter, from eating up the text.
	minHidden = 3
)

// scrub takes the address, everything in it, and the signing secret out of a text.
func (s secret) scrub(text string) string {
	parts := []string{s.URL, s.SigningSecret}

	if address, err := url.Parse(s.URL); err == nil {
		parts = append(parts, address.Host, address.Hostname(), address.RequestURI(), address.Path, address.EscapedPath(),
			address.RawQuery, address.Fragment)
		parts = append(parts, strings.Split(address.Path, "/")...)
		parts = append(parts, strings.Split(address.EscapedPath(), "/")...)

		for _, values := range address.Query() {
			parts = append(parts, values...)
		}
	}

	var forms []string

	for _, part := range parts {
		quoted := strconv.Quote(part)

		for _, form := range []string{part, url.QueryEscape(part), url.PathEscape(part), quoted[1 : len(quoted)-1]} {
			if len(form) >= minHidden {
				forms = append(forms, regexp.QuoteMeta(form))
			}
		}
	}

	if len(forms) == 0 {
		return text
	}

	// The longest first, or a part of one would leave the rest of it behind.
	slices.SortFunc(forms, func(a, b string) int { return cmp.Compare(len(b), len(a)) })

	// Neither the names of hosts nor escapes such as %2F care about the case.
	pattern, err := regexp.Compile("(?i)" + strings.Join(slices.Compact(forms), "|"))
	if err != nil {
		return hidden
	}

	return pattern.ReplaceAllLiteralString(text, hidden)
}
