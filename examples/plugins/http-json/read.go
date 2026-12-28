package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxBody       = 8 * 1024 * 1024
	maxValue      = 300
	connectWithin = 10 * time.Second
	idleTimeout   = 90 * time.Second
)

func newClient(insecure bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// The Ark sets HTTP_PROXY if there is one to go through.
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: connectWithin}).DialContext,
			TLSHandshakeTimeout: connectWithin,
			IdleConnTimeout:     idleTimeout,
			ForceAttemptHTTP2:   true,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: insecure}, //nolint:gosec // G402: only where an admin says so.
		},
		// The credentials are for the address that was entered, not for where it points on to.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// read asks the address and looks up the values in what it answers.
func (p *plugin) read(ctx context.Context, rawConfig, rawSecret json.RawMessage) (found payload, latencyMS int, err error) {
	config, err := readConfig(rawConfig)
	if err != nil {
		return payload{}, 0, err
	}

	secret, err := readSecret(rawSecret)
	if err != nil {
		return payload{}, 0, err
	}

	ctx, cancel := context.WithTimeout(ctx, config.timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, config.Method, config.URL, http.NoBody)
	if err != nil {
		return payload{}, 0, errors.New("the address is not valid")
	}

	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "ark-plugin-http-json")

	for name, content := range config.Headers {
		// This one is not among the others in Go.
		if strings.EqualFold(name, "Host") {
			request.Host = content

			continue
		}

		request.Header.Set(name, content)
	}

	if secret.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+secret.BearerToken)
	}

	if secret.HeaderName != "" {
		request.Header.Set(secret.HeaderName, secret.HeaderValue)
	}

	client := p.strict
	if config.AllowInsecureTLS {
		client = p.lenient
	}

	begun := time.Now()

	response, err := client.Do(request)
	if err != nil {
		return payload{}, 0, unreachable(err, config.timeout)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return payload{}, 0, fmt.Errorf("it answered %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return payload{}, 0, errors.New("the answer broke off")
	}

	if len(raw) > maxBody {
		return payload{}, 0, errors.New("it answered with too much")
	}

	latencyMS = int(math.Ceil(float64(time.Since(begun)) / float64(time.Millisecond)))

	decoder := json.NewDecoder(bytes.NewReader(raw))
	// Numbers stay as they are written.
	decoder.UseNumber()

	var answer any
	if err := decoder.Decode(&answer); err != nil {
		// The error would quote the answer.
		return payload{}, 0, errors.New("it did not answer with JSON")
	}

	found = payload{HTTPStatus: response.StatusCode, Values: make([]value, len(config.Fields))}
	for i, field := range config.Fields {
		found.Values[i] = valueOf(field, lookUp(answer, field.path))
	}

	return found, latencyMS, nil
}

// unreachable leaves out the address, which whoever sees the error knows.
func unreachable(err error, timeout time.Duration) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("no answer within %s", timeout)
	}

	var failure *url.Error
	if errors.As(err, &failure) {
		return failure.Err
	}

	return err
}

// valueOf keeps what is a number, a state or a short text.
func valueOf(field field, found any) value {
	result := value{Key: field.Key, Label: field.Label, Unit: field.Unit}

	switch found := found.(type) {
	case json.Number:
		result.Text = found.String()
		if number, err := found.Float64(); err == nil {
			result.Number = &number
		}
	case bool:
		result.State, result.Text = &found, strconv.FormatBool(found)
	case string:
		letters := []rune(strings.TrimSpace(found))
		result.Text = string(letters[:min(len(letters), maxValue)])

		// Some write their numbers as texts.
		if number, err := strconv.ParseFloat(result.Text, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
			result.Number = &number
		}
	default:
		result.Missing = true
	}

	return result
}

// step is one part of a path: a name, or the number of an item in a list.
type step struct {
	name   string
	index  int
	isItem bool
}

// parsePath reads a path such as data.items[0].value or data.items.0.value.
func parsePath(raw string) (steps []step, ok bool) {
	raw = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "$"), ".")
	if raw == "" || len(raw) > maxText {
		return nil, false
	}

	for part := range strings.SplitSeq(raw, ".") {
		name, items, found := strings.Cut(part, "[")

		if name != "" {
			steps = append(steps, step{name: name})
		} else if !found || len(steps) > 0 {
			return nil, false
		}

		if !found {
			continue
		}

		items, closed := strings.CutSuffix(items, "]")
		if !closed {
			return nil, false
		}

		for item := range strings.SplitSeq(items, "][") {
			index, err := strconv.Atoi(item)
			if err != nil || index < 0 {
				return nil, false
			}

			steps = append(steps, step{index: index, isItem: true})
		}
	}

	return steps, true
}

// lookUp follows a path, and returns nil if it leads nowhere.
func lookUp(in any, path []step) any {
	for _, step := range path {
		switch container := in.(type) {
		case map[string]any:
			if step.isItem {
				return nil
			}

			in = container[step.name]
		case []any:
			index := step.index

			if !step.isItem {
				var err error
				if index, err = strconv.Atoi(step.name); err != nil {
					return nil
				}
			}

			if index < 0 || index >= len(container) {
				return nil
			}

			in = container[index]
		default:
			return nil
		}
	}

	return in
}
