package cliproxy

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	// maxLogLine is how much of a line of a log is shown, in bytes, and maxLogScan how much of it is
	// looked at.
	maxLogLine = 4 * 1024
	maxLogScan = 16 * 1024

	// overlap is how much of a file is looked at beyond what is shown, in bytes, as what is shown may
	// begin or end within a credential.
	overlap = 128 * 1024

	hiddenText = "[hidden]"
)

// A log has whole requests in it, along with whatever files and commands someone has sent. So what
// stands next to a telling name is hidden whatever it looks like, and what looks like a credential
// whatever its name is.
var (
	secretName = regexp.MustCompile(`(?i)(?:authorization|cookies?` +
		`|(?:api|private|secret|access|signing|encryption|management|master|auth|account|shared|service|session)[_-]?(?:access[_-]?)?keys?` +
		`|[_-]keys?|tokens?|secrets?|password|passwd|passphrase|passcode|pwd|credentials?|signature|session[_-]?id|code[_-]?verifier)`)

	// logged are credentials that are known by how they look, or by what is right in front of them.
	// The group is what to hide.
	logged = []*regexp.Regexp{
		regexp.MustCompile(`(?s)(-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z))`),
		regexp.MustCompile(`(?i)\bbearer\s+([^\s"',;\\\]]+)`),
		regexp.MustCompile(`(?i)\bkey["']?\s*[=:]\s*["']?([^\s"',;&\\]{6,})`),
		regexp.MustCompile(`(?i)\b((?:sk|pk|rk|ghp|gho|ghu|ghs|glpat|xai|xox[a-z])[-_][A-Za-z0-9_-]{8,})`),
		regexp.MustCompile(`\b(eyJ[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)*)`),
		regexp.MustCompile(`(?i)[?&](?:key|code|state|sig|auth)=([^&\s"'\\]+)`),
		// name:password@ in an address, where the password may have an @ in it too.
		regexp.MustCompile(`://([^/\s"'\\]+)@`),
	}

	// scheme comes before a credential, and says what kind it is.
	scheme = regexp.MustCompile(`(?i)^(?:bearer|basic|digest|token|apikey)[ \t]+`)
	// newLine is the end of a line, also where all of the text is within another.
	newLine = regexp.MustCompile(`^(?:\r?\n|(?:\\+r)?\\+n)`)
	// listItem is a line of a list, as YAML has it.
	listItem = regexp.MustCompile(`^(?:\r?\n|(?:\\+r)?\\+n)[ \t]*-[ \t]+((?:[^\r\n\\]|\\+[^\\nr\r\n])+)`)
	// noSecret is a value that says there is none.
	noSecret = regexp.MustCompile(`^(?:null|true|false|nil)\b`)
)

// span is a part of a text, in bytes.
type span struct{ from, to int }

// spans finds the credentials in a part of a log, in their order and without overlaps.
func (h hider) spans(text string) []span {
	var found []span

	for _, secret := range h {
		for at := 0; secret != ""; {
			next := strings.Index(text[at:], secret)
			if next < 0 {
				break
			}

			found = append(found, span{at + next, at + next + len(secret)})
			at += next + len(secret)
		}
	}

	for _, pattern := range logged {
		for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
			found = append(found, span{match[2], match[3]})
		}
	}

	for _, match := range word.FindAllStringIndex(text, -1) {
		if looksRandom(text[match[0]:match[1]]) {
			found = append(found, span{match[0], match[1]})
		}
	}

	for _, match := range secretName.FindAllStringIndex(text, -1) {
		found = append(found, valuesAfter(text, match[0], match[1])...)
	}

	slices.SortFunc(found, func(a, b span) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(b.to, a.to)) })

	merged := found[:0]

	for _, one := range found {
		if last := len(merged) - 1; last >= 0 && one.from <= merged[last].to {
			merged[last].to = max(merged[last].to, one.to)
		} else if one.from < one.to {
			merged = append(merged, one)
		}
	}

	return merged
}

func isQuote(char byte) bool { return char == '"' || char == '\'' || char == '`' }

func skipBlanks(text string, at int) int {
	for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
		at++
	}

	return at
}

// quoteAt says whether a quote begins here, which within another text has backslashes in front of
// it, and how many.
func quoteAt(text string, at int) (slashes int, ok bool) {
	for at+slashes < len(text) && text[at+slashes] == '\\' {
		slashes++
	}

	return slashes, at+slashes < len(text) && isQuote(text[at+slashes])
}

// valuesAfter returns what a name in a log stands for, if it is the name of anything.
func valuesAfter(text string, from, at int) []span {
	name := strings.ToLower(text[from:at])
	flag := strings.HasPrefix(text[wordStart(text, from):], "--")

	if slashes, ok := quoteAt(text, at); ok {
		at += slashes + 1
	}

	after, sign := skipBlanks(text, at), byte(0)

	switch {
	case after < len(text) && (text[after] == ':' || text[after] == '='):
		sign = text[after]
		after++
		// As in := and =>.
		if after < len(text) && (text[after] == '=' || text[after] == '>') {
			after++
		}
	case flag && after > at:
		// As in --password abc.
	default:
		return nil
	}

	header := sign == ':' && startsLine(text, from)
	after = skipBlanks(text, after)

	switch slashes, quoted := quoteAt(text, after); {
	case after >= len(text) || text[after] == '{':
		return nil
	case quoted:
		return []span{{after + slashes + 1, endOfQuote(text, after, slashes)}}
	case header && !newLine.MatchString(text[after:]):
		return []span{{after, endOfLine(text, after)}}
	case text[after] == '[':
		return []span{{after + 1, endOfList(text, after+1)}}
	case newLine.MatchString(text[after:]):
		return listAfter(text, after)
	case strings.HasPrefix(name, "authorization"), strings.HasPrefix(name, "cookie"):
		return []span{{after, endOfHeader(text, after)}}
	// The number of tokens is no secret.
	case name == "tokens", noSecret.MatchString(text[after:]):
		return nil
	default:
		return []span{{after, endOfWord(text, after+len(scheme.FindString(text[after:])))}}
	}
}

func isNamePart(char byte) bool {
	return char == '_' || char == '-' || class(char) != 0
}

// wordStart returns where the word begins that something is the end of, if that is not far.
func wordStart(text string, at int) int {
	for limit := max(0, at-64); at > limit && isNamePart(text[at-1]); {
		at--
	}

	return at
}

// startsLine says whether there is nothing but the rest of a name before something on its line, as
// with a header.
func startsLine(text string, at int) bool {
	at = wordStart(text, at)

	for at > 0 && strings.IndexByte(" \t<>*", text[at-1]) >= 0 {
		at--
	}

	return at == 0 || text[at-1] == '\n'
}

func endOfLine(text string, at int) int {
	if end := strings.IndexAny(text[at:], "\r\n"); end >= 0 {
		return at + end
	}

	return len(text)
}

// endOfQuote returns where a text in quotes ends. A quote within it has more backslashes in front
// of it than the ones around it. One that is not closed ends with its line.
func endOfQuote(text string, at, slashes int) int {
	at += slashes
	quote, run := text[at], 0

	for at++; at < len(text); at++ {
		switch char := text[at]; {
		case char == '\\':
			run++

			continue
		case char == '\n':
			return at
		case char == quote && run%(2*(slashes+1)) == slashes:
			return at - slashes
		}

		run = 0
	}

	return len(text)
}

// endOfList returns where a list in brackets ends, those within quotes aside.
func endOfList(text string, at int) int {
	for at < len(text) {
		slashes, quoted := quoteAt(text, at)

		switch {
		case quoted:
			at = min(endOfQuote(text, at, slashes)+slashes+1, len(text))
		case text[at] == ']', text[at] == '\n' && !isSpaced(text, at):
			return at
		default:
			at++
		}
	}

	return len(text)
}

// isSpaced says whether a list goes on after a new line.
func isSpaced(text string, at int) bool {
	at++
	for at < len(text) && unicode.IsSpace(rune(text[at])) {
		at++
	}

	_, quoted := quoteAt(text, at)

	return quoted || (at < len(text) && text[at] == ']')
}

// listAfter returns the lines of a list that follow a name.
func listAfter(text string, at int) []span {
	var found []span

	for {
		match := listItem.FindStringSubmatchIndex(text[at:])
		if match == nil {
			return found
		}

		found = append(found, span{at + match[2], at + match[3]})
		at += match[1]
	}
}

// endOfHeader returns where a header ends that is not alone on its line, as in a command.
func endOfHeader(text string, at int) int {
	for ; at < len(text); at++ {
		if isQuote(text[at]) || text[at] == ']' || text[at] == '\n' || (text[at] == '\\' && newLine.MatchString(text[at:])) {
			break
		}

		if slashes, quoted := quoteAt(text, at); quoted && slashes > 0 {
			break
		}
	}

	return at
}

// endOfWord returns where a value without quotes ends. A slash can have a backslash in front of it.
func endOfWord(text string, at int) int {
	for ; at < len(text); at++ {
		char := text[at]
		if char == '\\' && at+1 < len(text) && text[at+1] == '/' {
			continue
		}

		if char <= ' ' || char == '&' || char == '\\' || isQuote(char) {
			break
		}
	}

	return at
}

// render returns a part of a text with something else in place of what is hidden, also where that
// is only partly within it.
func render(text string, hidden []span, from, to int) string {
	var out strings.Builder

	for _, one := range hidden {
		if one.to <= from || one.from >= to {
			continue
		}

		if one.from > from {
			out.WriteString(text[from:one.from])
		}

		out.WriteString(hiddenText)

		from = one.to
	}

	if from < to {
		out.WriteString(text[from:to])
	}

	return strings.ToValidUTF8(out.String(), "")
}

// line makes a line of a log fit to be shown.
func (h hider) line(text string) string {
	text = strings.ToValidUTF8(text, "")
	text = text[:min(len(text), maxLogScan)]
	shown := render(text, h.spans(text), 0, min(len(text), maxLogLine))

	if len(text) > maxLogLine {
		shown += "…"
	}

	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, shown)
}

// file makes a file fit to be shown, in at most so many bytes. How a request began and how it ended
// say the most, so what is too much is left out in between.
func (h hider) file(text string, most int) (shown string, shortened bool) {
	const gap = "\n[… the middle was left out …]\n"

	text = strings.ToValidUTF8(text, "")

	if len(text) <= most {
		if shown = plain(render(text, h.spans(text), 0, len(text))); len(shown) <= most {
			return shown, false
		}
	}

	// What stands for a credential can be longer than the credential, so some room is left for it.
	half := func(text string, from, to, most int, end bool) string {
		first, last := max(0, from-overlap), min(len(text), to+overlap)
		part := plain(render(text[first:last], h.spans(text[first:last]), from-first, to-first))

		if len(part) > most && end {
			part = part[len(part)-most:]
		}

		return strings.ToValidUTF8(part[:min(len(part), most)], "")
	}

	most -= len(gap)
	head, tail := most/4, most-most/4
	before := lineEnd(text, min(head, len(text)))
	after := max(before, lineStart(text, max(0, len(text)-tail)))

	return half(text, 0, before, head, false) + gap + half(text, after, len(text), tail, true), true
}

// lineEnd returns where the line before a place ends, unless that is far away.
func lineEnd(text string, at int) int {
	if end := strings.LastIndexByte(text[:at], '\n'); end > at/2 {
		return end
	}

	return at
}

// lineStart returns where the line after a place begins, unless that is far away.
func lineStart(text string, at int) int {
	if next := strings.IndexByte(text[at:], '\n'); next >= 0 && next < (len(text)-at)/2 {
		return at + next + 1
	}

	return at
}

// plain takes out what a page has no use for, and keeps the lines.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}

		return r
	}, text)
}
