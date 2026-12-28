// Package rest has what the connectors to HTTP APIs share: reading their settings strictly, and
// asking for JSON without letting credentials go astray.
package rest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"reflect"
	"strings"
	"unicode"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const maxCredential = 1024

// Decode reads a config or a secret and refuses fields it does not know. The error never quotes
// a value, which may be a credential in the wrong place.
func Decode(raw json.RawMessage, what string, into any) error {
	if err := knownFields(raw, what, into); err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(into)
	if err == nil {
		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return domain.Invalid("the %s must be one object", what)
		}

		return nil
	}

	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) && mismatch.Field != "" {
		return domain.Invalid("%q in the %s is of the wrong type", mismatch.Field, what)
	}

	return domain.Invalid("the %s must be an object", what)
}

// knownFields refuses names that are only almost those of a field. The decoder takes them for the
// field, whatever their case, and of two spellings the last. Which one that is changes when the
// database puts the names in another order: the address that was checked would not be the one
// that gets the credentials.
func knownFields(raw json.RawMessage, what string, into any) error {
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil {
		return nil //nolint:nilerr // The decoder comes next, and says what is wrong.
	}

	known := map[string]bool{}

	for field := range reflect.TypeOf(into).Elem().Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		known[name] = true
	}

	for name := range given {
		if !known[name] {
			return domain.Invalid("the %s has no field %q", what, domain.CleanReason(name))
		}
	}

	return nil
}

// BaseURL returns the address of an API in one way of writing it, without a slash at the end.
func BaseURL(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", domain.Invalid("base_url is needed, such as https://server.example.com:8443")
	}

	link, err := domain.NormalizeLink(raw)
	if err != nil {
		return "", domain.InvalidIn("base_url", err)
	}

	parsed, err := url.Parse(link)
	if err != nil {
		return "", domain.Invalid("base_url is not an address")
	}

	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", domain.Invalid("base_url must be the address alone, without anything after ? or #")
	}

	parsed.Host = strings.ToLower(parsed.Host)

	return strings.TrimRight(parsed.String(), "/"), nil
}

// Credential says what is wrong with one field of a secret, without quoting it. Spaces are
// refused rather than cut off: what is sent has to be what is stored, or it could not be hidden
// in messages.
func Credential(name, value string) error {
	switch {
	case value == "":
		return domain.Invalid("%s is needed", name)
	case len(value) > maxCredential:
		return domain.Invalid("%s is too long", name)
	case strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII
	}):
		return domain.Invalid("%s must not have spaces or special characters in it", name)
	default:
		return nil
	}
}
