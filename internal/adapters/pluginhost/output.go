package pluginhost

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

const (
	// maxTail is how much is kept of what a plugin has written to its standard error.
	maxTail = 4 * 1024
	// maxExcerpt is how much of that there is to say why it ended.
	maxExcerpt = 400
	// maxSecrets is how many of the credentials it was given are remembered. There are not that many
	// connectors and channels.
	maxSecrets = 200
)

// breakdown is how a program written in Go begins to say why it ends. One whose memory has run out may do
// so with a signal too.
var breakdown = regexp.MustCompile(`^(panic|fatal error|SIG[A-Z]+): `)

// output is what a plugin writes, without the credentials that it was given.
type output struct {
	log logging.Logger

	mu   sync.Mutex
	tail []byte
	line []byte
	// cause is the last line that says why a program breaks down. What follows it is where in the program
	// that was, and longer than the tail.
	cause   string
	secrets []json.RawMessage
}

// given has a secret taken out of everything from now on.
func (o *output) given(secret json.RawMessage) {
	o.mu.Lock()
	defer o.mu.Unlock()

	for _, known := range o.secrets {
		if string(known) == string(secret) {
			return
		}
	}

	if len(o.secrets) == maxSecrets {
		o.secrets = o.secrets[1:]
	}

	o.secrets = append(o.secrets, append(json.RawMessage{}, secret...))
}

func (o *output) hide(text string) string {
	for _, secret := range o.secrets {
		text = telemetry.HideSecret(text, secret)
	}

	return text
}

// Write takes what comes on the standard error, and passes whole lines on to the log.
func (o *output) Write(written []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.tail = append(o.tail, written...)
	o.tail = append([]byte{}, o.tail[max(0, len(o.tail)-maxTail):]...)

	for _, letter := range written {
		if letter != '\n' {
			// The rest of an endless line is of no use, and half of a credential could not be told from text.
			if len(o.line) < maxTail {
				o.line = append(o.line, letter)
			}

			continue
		}

		if line := strings.TrimSpace(strings.ToValidUTF8(string(o.line), "")); line != "" {
			if breakdown.MatchString(line) {
				o.cause = line
			}

			o.log.Debug(context.Background(), "a plugin says", "text", domain.CleanReason(o.hide(line)))
		}

		o.line = o.line[:0]
	}

	return len(written), nil
}

// excerpt is why the plugin broke down, if it said so, and otherwise the end of what it said.
func (o *output) excerpt() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.cause != "" {
		return domain.CleanReason(o.hide(o.cause))
	}

	text := strings.TrimSpace(strings.ToValidUTF8(string(o.tail), ""))

	letters := []rune(o.hide(text))
	if len(letters) > maxExcerpt {
		letters = letters[len(letters)-maxExcerpt:]
	}

	return domain.CleanReason(string(letters))
}
