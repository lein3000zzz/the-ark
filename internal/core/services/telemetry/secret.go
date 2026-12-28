package telemetry

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxSecretSize = 16 * 1024
	// minHidden keeps a secret of a letter or two from tearing holes into every message.
	minHidden = 4
	hidden    = "[hidden]"
)

var noSecret = json.RawMessage("{}")

// secretContext ties encrypted credentials to their connector: put into another one, they do
// not open.
func secretContext(id uuid.UUID) string { return "connector/" + id.String() + "/secret" }

// parseSecret returns the credentials that were sent, or nothing if every field is empty: that
// is how a form says that the saved ones stay.
func parseSecret(raw json.RawMessage) (json.RawMessage, error) {
	if text := strings.TrimSpace(string(raw)); text == "" || text == "null" {
		return nil, nil
	}

	clean, err := domain.CleanObject(raw)
	if err != nil {
		return nil, domain.Invalid("the connector's secret must be an object")
	}

	if len(clean) > maxSecretSize {
		return nil, domain.Invalid("the connector's secret must be at most %d KiB", maxSecretSize/1024)
	}

	var fields map[string]any
	if err := json.Unmarshal(clean, &fields); err != nil {
		return nil, domain.Invalid("the connector's secret must be an object")
	}

	for _, value := range fields {
		if value != nil && value != "" {
			return clean, nil
		}
	}

	return nil, nil
}

// RefuseCredentials keeps a credential out of the config, where it would be stored, shown and
// exported in the clear. Drivers check their fields themselves; this is for one that forgets.
func RefuseCredentials(config any) error {
	switch config := config.(type) {
	case map[string]any:
		for key, value := range config {
			if isCredential(key) {
				return domain.Invalid("%q belongs in the secret, not in its config", key)
			}

			if err := RefuseCredentials(value); err != nil {
				return err
			}
		}
	case []any:
		for _, value := range config {
			if err := RefuseCredentials(value); err != nil {
				return err
			}
		}
	}

	return nil
}

// isCredential goes by the whole name: a token_id, for one, is no secret.
func isCredential(key string) bool {
	switch strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(key)) {
	case "password", "passwd", "passphrase", "secret", "token", "apikey", "accesstoken", "authtoken", "bearertoken",
		"refreshtoken", "tokensecret", "clientsecret", "secretkey", "privatekey", "authorization", "credentials":
		return true
	default:
		return false
	}
}

// credentialsIn leaves out of a secret what the plugin says is no credential, such as the name of a
// token, which is a part of some answers. A field that the plugin does not describe stays in.
func credentialsIn(secret json.RawMessage, manifest domain.PluginManifest) json.RawMessage {
	var fields map[string]any
	if err := json.Unmarshal(secret, &fields); err != nil {
		return secret
	}

	for _, field := range manifest.SecretSchema {
		if !field.Secret {
			delete(fields, field.Key)
		}
	}

	raw, err := json.Marshal(fields)
	if err != nil {
		return secret
	}

	return raw
}

// HideSecret takes the credentials out of a message, as errors quote addresses and answers.
func HideSecret(text string, secret json.RawMessage) string {
	var fields any
	if err := json.Unmarshal(secret, &fields); err != nil {
		return text
	}

	values := texts(fields)
	// The longest first, as one may be a part of another.
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })

	for _, value := range values {
		if len(value) < minHidden {
			continue
		}

		for _, form := range append(quoted(value), value, url.QueryEscape(value), url.PathEscape(value)) {
			text = strings.ReplaceAll(text, form, hidden)
		}
	}

	return text
}

// quoted returns what a text is within JSON, with and without what HTML could take for its own. Whoever is
// given a secret gets it like that.
func quoted(text string) []string {
	var forms []string

	for _, escape := range []bool{true, false} {
		var out bytes.Buffer

		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(escape)

		if err := encoder.Encode(text); err == nil {
			// Without the quotes around it.
			forms = append(forms, strings.TrimSuffix(strings.TrimPrefix(out.String(), `"`), "\"\n"))
		}
	}

	return forms
}

func texts(value any) []string {
	var found []string

	switch value := value.(type) {
	case string:
		found = append(found, value)
	case []any:
		for _, inner := range value {
			found = append(found, texts(inner)...)
		}
	case map[string]any:
		for _, inner := range value {
			found = append(found, texts(inner)...)
		}
	}

	return found
}
