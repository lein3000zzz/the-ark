package updater

import (
	"bytes"
	"io"
	"regexp"
	"strings"
)

// minSecret keeps a short value, such as "on", from being taken out of every other word.
const minSecret = 4

var (
	// secretName finds the variables whose values nobody but the containers should see.
	secretName = regexp.MustCompile(`(?i)(SECRET|PASS|TOKEN|KEY|CREDENTIAL)`)
	// quotesEnv finds the lines in which Compose repeats what is written in an env file. A
	// password with a $ in it is taken for the name of a variable, which "is not set".
	quotesEnv = regexp.MustCompile(`(?i)variable is not set|invalid (template|interpolation)|failed to read|unexpected character`)
)

// secretsIn returns the values in an env file that must not get into a log.
func secretsIn(content string) []string {
	var found []string

	for line := range strings.Lines(content) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(name, "#") || !secretName.MatchString(name) {
			continue
		}

		value = strings.TrimSpace(value)
		for _, variant := range []string{value, strings.Trim(value, `'"`)} {
			if len(variant) >= minSecret {
				found = append(found, variant)
			}
		}
	}

	return found
}

// redactor passes on whole lines, without those that quote an env file and without secrets.
type redactor struct {
	out     io.Writer
	secrets []string
	rest    []byte
}

func (r *redactor) Write(p []byte) (int, error) {
	r.rest = append(r.rest, p...)

	for {
		end := bytes.IndexByte(r.rest, '\n')
		if end < 0 {
			return len(p), nil
		}

		line := string(r.rest[:end+1])
		r.rest = r.rest[end+1:]

		if err := r.pass(line); err != nil {
			return len(p), err
		}
	}
}

// Close passes on what came after the last line break.
func (r *redactor) Close() error {
	line := string(r.rest)
	r.rest = nil

	return r.pass(line)
}

func (r *redactor) pass(line string) error {
	if line == "" || quotesEnv.MatchString(line) {
		return nil
	}

	for _, secret := range r.secrets {
		line = strings.ReplaceAll(line, secret, "•••")
	}

	_, err := io.WriteString(r.out, line)

	return err
}
