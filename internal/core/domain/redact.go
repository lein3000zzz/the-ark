package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Redacted stands for what strangers must not see.
const Redacted = "•••"

// maxPublicText is how long any text of a plugin on a public page can be.
const maxPublicText = 500

// addresses finds what leads to a machine or a person within a text: a URL, a mail address, a
// name on a tailnet, and IPv4 with or without a port or the size of a network.
var addresses = regexp.MustCompile(
	`(?i)[a-z][a-z0-9+.-]*://\S+|[^\s@"'<>()]+@[^\s@"'<>()]+|[a-z0-9_.-]+\.ts\.net\b(:\d+)?|` +
		`\d{1,3}(\.\d{1,3}){3}(:\d+|/\d+)?`)

// localNames finds the names of machines in a network at home.
var localNames = regexp.MustCompile(`(?i)\b[a-z0-9_-]+(\.[a-z0-9_-]+)*\.(lan|local|localdomain|internal|intranet|home\.arpa)\b(:\d+)?`)

// maybeIPv6 finds what might be an IPv6 address, as a time of day looks much the same.
var maybeIPv6 = regexp.MustCompile(`(?i)[0-9a-f]*:[0-9a-f:.]*:[0-9a-f:.]*`)

// PublicText makes a name fit for strangers. Names are shown only where an embed is set up for it or
// cannot do without them, and still must not have addresses in them.
func PublicText(text string, longest int) string {
	// Shortened last: of an address that is cut in two, the first half would not look like one.
	return shorten(withoutAddresses(oneLine(text)), longest)
}

func shorten(text string, longest int) string {
	if letters := []rune(text); len(letters) > longest {
		return string(letters[:longest]) + "…"
	}

	return text
}

func withoutAddresses(text string) string {
	return maybeIPv6.ReplaceAllStringFunc(addresses.ReplaceAllString(text, Redacted), func(found string) string {
		if hasIPv6(found) {
			return Redacted
		}

		return found
	})
}

// hasIPv6 also looks without the first and the last group, which may be the end of a word before
// the address and the port after it.
func hasIPv6(text string) bool {
	text = strings.TrimRight(text, ".")
	_, headless, _ := strings.Cut(text, ":")

	for _, part := range []string{text, headless} {
		tailless := part
		if at := strings.LastIndex(part, ":"); at >= 0 {
			tailless = part[:at]
		}

		for _, candidate := range []string{part, tailless} {
			if _, err := netip.ParseAddr(candidate); err == nil {
				return true
			}
		}
	}

	return false
}

// Redaction is a second look at what a plugin wants strangers to see. The plugin has already left out
// what must not be public; this takes the addresses out of what is left.
type Redaction struct {
	// LocalNames takes out the names of machines at home as well. It is for plugins whose code nobody
	// here has looked at, and who may not have asked whether to show them.
	LocalNames bool
}

func (r Redaction) line(text string) string {
	text = withoutAddresses(text)
	if r.LocalNames {
		text = localNames.ReplaceAllString(text, Redacted)
	}

	return text
}

// Text makes one text fit for strangers.
func (r Redaction) Text(text string) string { return shorten(r.line(oneLine(text)), maxPublicText) }

func (r Redaction) markdown(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = r.line(line)
	}

	return strings.Join(lines, "\n")
}

// Object returns an object with every text in it fit for strangers, or nil if it is none.
func (r Redaction) Object(raw json.RawMessage) json.RawMessage {
	clean, err := CleanObject(raw)
	if err != nil {
		return nil
	}

	return MapTexts(clean, r.Text)
}

// Blocks is CleanBlocks for strangers. They get no buttons and no links, and no addresses in any text.
func (r Redaction) Blocks(blocks []UIBlock) []UIBlock {
	return blockCleaner{text: r.Text, public: &r}.all(blocks, true)
}

// MapTexts returns JSON with every text in it changed, those that name a field included. It is nil
// for what is no JSON.
func MapTexts(raw json.RawMessage, change func(string) string) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	// Numbers stay as they are written.
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil
	}

	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(textsOf(value, change)); err != nil {
		return nil
	}

	return bytes.TrimSpace(out.Bytes())
}

// textsOf is MapTexts for what is decoded already.
func textsOf(value any, change func(string) string) any {
	switch value := value.(type) {
	case string:
		return change(value)
	case []any:
		changed := make([]any, len(value))
		for i, inner := range value {
			changed[i] = textsOf(inner, change)
		}

		return changed
	case map[string]any:
		changed := make(map[string]any, len(value))
		// In their order, so that the same comes out every time.
		for _, key := range slices.Sorted(maps.Keys(value)) {
			name := change(key)
			// Two names may have become the same one.
			for number := 2; hasKey(changed, name); number++ {
				name = fmt.Sprintf("%s %d", change(key), number)
			}

			changed[name] = textsOf(value[key], change)
		}

		return changed
	default:
		return value
	}
}

func hasKey(object map[string]any, key string) bool {
	_, ok := object[key]

	return ok
}
