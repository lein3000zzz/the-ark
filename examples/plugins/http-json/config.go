package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

const (
	defaultTimeoutSec = 10
	// The Ark gives up after 20 seconds.
	maxTimeoutSec = 15

	maxFields  = 30
	maxHeaders = 20
	maxText    = 200
)

// config is what an admin enters. All of it is shown and exported.
type config struct {
	URL              string            `json:"url"`
	Method           string            `json:"method"`
	Headers          map[string]string `json:"headers"`
	TimeoutSec       *float64          `json:"timeout_sec"`
	AllowInsecureTLS bool              `json:"allow_insecure_tls"`
	Fields           []field           `json:"fields"`

	address *url.URL
	timeout time.Duration
}

// field is a value to read.
type field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	JSONPath string `json:"json_path"`
	Unit     string `json:"unit"`

	path []step
}

// fieldKey is what a metric can be called.
var fieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)

// taken are the metrics that every connector has.
var taken = []string{"up", "latency_ms"}

// sensitive are headers that carry credentials.
var sensitive = []string{"authorization", "proxy-authorization", "cookie", "x-api-key", "x-auth-token"}

func readConfig(raw json.RawMessage) (config, error) {
	var c config
	if err := pluginsdk.Decode(raw, "config", &c); err != nil {
		return config{}, err
	}

	for _, check := range []func(*config) error{(*config).checkRequest, (*config).checkHeaders, (*config).checkFields} {
		if err := check(&c); err != nil {
			return config{}, err
		}
	}

	return c, nil
}

func (c *config) checkRequest() error {
	c.URL = strings.TrimSpace(c.URL)

	address, err := url.Parse(c.URL)
	if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" {
		return pluginsdk.Invalid("url must be an address that begins with http:// or https://")
	}

	if address.User != nil {
		return pluginsdk.Invalid("url must not have credentials in it, they belong in the secret")
	}

	c.address = address

	if c.Method == "" {
		c.Method = http.MethodGet
	}

	if c.Method != http.MethodGet && c.Method != http.MethodPost {
		return pluginsdk.Invalid("method must be GET or POST")
	}

	seconds := float64(defaultTimeoutSec)
	if c.TimeoutSec != nil {
		seconds = *c.TimeoutSec
	}

	if seconds < 1 || seconds > maxTimeoutSec {
		return pluginsdk.Invalid("timeout_sec must be from 1 to %d", maxTimeoutSec)
	}

	c.timeout = time.Duration(seconds * float64(time.Second))

	return nil
}

func (c *config) checkHeaders() error {
	if len(c.Headers) > maxHeaders {
		return pluginsdk.Invalid("there can be at most %d headers", maxHeaders)
	}

	for name, content := range c.Headers {
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(content) {
			return pluginsdk.Invalid("headers has one that cannot be sent")
		}

		if slices.Contains(sensitive, strings.ToLower(name)) {
			return pluginsdk.Invalid("the header %s belongs in the secret, not in the config", name)
		}
	}

	return nil
}

func (c *config) checkFields() error {
	if len(c.Fields) == 0 || len(c.Fields) > maxFields {
		return pluginsdk.Invalid("fields must have 1 to %d values", maxFields)
	}

	known := map[string]bool{}

	for i := range c.Fields {
		field := &c.Fields[i]

		if !fieldKey.MatchString(field.Key) || slices.Contains(taken, field.Key) || known[field.Key] {
			return pluginsdk.Invalid("the key %q is taken, or has something else in it than small letters, digits and _", field.Key)
		}

		known[field.Key] = true

		if len(field.Label) > maxText || len(field.Unit) > maxText {
			return pluginsdk.Invalid("the label and the unit of %q must be shorter", field.Key)
		}

		if field.Label == "" {
			field.Label = field.Key
		}

		var ok bool
		if field.path, ok = parsePath(field.JSONPath); !ok {
			return pluginsdk.Invalid("the json_path of %q must be like data.items[0].value", field.Key)
		}
	}

	return nil
}

// secret is empty for an address that needs none.
type secret struct {
	BearerToken string `json:"bearer_token"`
	HeaderName  string `json:"header_name"`
	HeaderValue string `json:"header_value"`
}

func readSecret(raw json.RawMessage) (secret, error) {
	var s secret
	if err := pluginsdk.Decode(raw, "secret", &s); err != nil {
		return secret{}, err
	}

	if (s.HeaderName == "") != (s.HeaderValue == "") {
		return secret{}, pluginsdk.Invalid("another header needs both a name and a value")
	}

	if s.HeaderName != "" && !httpguts.ValidHeaderFieldName(s.HeaderName) {
		return secret{}, pluginsdk.Invalid("header_name is not the name of a header")
	}

	for name, content := range map[string]string{"bearer_token": s.BearerToken, "header_value": s.HeaderValue} {
		if !httpguts.ValidHeaderFieldValue(content) || content != strings.TrimSpace(content) {
			return secret{}, pluginsdk.Invalid("%s has something in it that cannot be sent, such as a line break", name)
		}
	}

	return s, nil
}
