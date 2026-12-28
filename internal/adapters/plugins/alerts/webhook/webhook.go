// Package webhook posts alerts as JSON to an address that someone chose.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	userAgent = "the-ark"

	eventHeader     = "X-Ark-Event"
	signatureHeader = "X-Ark-Signature-256"

	defaultTimeoutSec = 10
	minTimeoutSec     = 1
	maxTimeoutSec     = 30

	minSigningSecret = 8
	maxSigningSecret = 512

	dialTimeout = 10 * time.Second
	idleTimeout = 90 * time.Second

	maxAnswer = 64 * 1024
	// maxRetryAfter is the longest that the other side can put an alert off at a time.
	maxRetryAfter = time.Hour
)

var _ ports.AlertChannelPlugin = (*Channel)(nil)

// Channel posts alerts to webhooks.
type Channel struct {
	// These are transports and not clients, as a client looks into where a redirect leads, and puts the
	// address into its errors.
	strict, lenient *http.Transport
	now             func() time.Time
}

// New returns a Channel, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Channel {
	return &Channel{strict: newTransport(proxy, false), lenient: newTransport(proxy, true), now: time.Now}
}

func newTransport(proxy *url.URL, skipVerify bool) *http.Transport {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: dialTimeout}).DialContext,
		TLSHandshakeTimeout: dialTimeout,
		IdleConnTimeout:     idleTimeout,
		ForceAttemptHTTP2:   true,
	}

	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}

	if skipVerify {
		//nolint:gosec // G402: for servers with a certificate of their own, one channel at a time.
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	return transport
}

type config struct {
	TimeoutSec       *int `json:"timeout_sec"`
	AllowInsecureTLS bool `json:"allow_insecure_tls"`
}

func (c config) timeout() time.Duration {
	if c.TimeoutSec == nil {
		return defaultTimeoutSec * time.Second
	}

	return time.Duration(*c.TimeoutSec) * time.Second
}

type secret struct {
	URL           string `json:"url"`
	SigningSecret string `json:"signing_secret"`
}

func parseConfig(raw json.RawMessage) (config, error) {
	var cfg config
	if err := rest.Decode(raw, "config", &cfg); err != nil {
		return config{}, err
	}

	if timeout := cfg.timeout(); timeout < minTimeoutSec*time.Second || timeout > maxTimeoutSec*time.Second {
		return config{}, domain.Invalid("timeout_sec must be from %d to %d", minTimeoutSec, maxTimeoutSec)
	}

	return cfg, nil
}

func parseSecret(raw json.RawMessage) (secret, error) {
	var given secret
	if err := rest.Decode(raw, "secret", &given); err != nil {
		return secret{}, err
	}

	if strings.TrimSpace(given.URL) == "" {
		return secret{}, domain.Invalid("url is needed, such as https://hooks.example.com/ark")
	}

	var err error
	if given.URL, err = domain.NormalizeLink(given.URL); err != nil {
		return secret{}, domain.InvalidIn("url", err)
	}

	if given.SigningSecret == "" {
		return given, nil
	}

	unprintable := func(r rune) bool { return r < ' ' || r > '~' }
	if size := len(given.SigningSecret); size < minSigningSecret || size > maxSigningSecret ||
		strings.ContainsFunc(given.SigningSecret, unprintable) {
		return secret{}, domain.Invalid("signing_secret must have %d to %d characters, all of them plain ones", minSigningSecret, maxSigningSecret)
	}

	return given, nil
}

// ValidateConfig says what is wrong with a config.
func (c *Channel) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret says what is wrong with a secret, without quoting it.
func (c *Channel) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// Test posts a test alert, which has no incidents in it.
func (c *Channel) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	latency, err := c.post(ctx, cfg, secret, domain.AlertMessage{
		Event: domain.AlertTest, Severity: domain.SeverityWarning, Title: "Test alert",
		Text: "Alerts of this channel arrive here. There is nothing to do.", At: c.now(),
	})
	if err != nil {
		return ports.TestResult{}, err
	}

	return ports.TestResult{Message: "The webhook took the test alert", LatencyMS: latency}, nil
}

// Send posts the message.
func (c *Channel) Send(ctx context.Context, cfg, secret json.RawMessage, message domain.AlertMessage) (domain.AlertRefs, error) {
	_, err := c.post(ctx, cfg, secret, message)

	return nil, err
}

// post returns how long it took the other side to answer.
func (c *Channel) post(ctx context.Context, rawConfig, rawSecret json.RawMessage, message domain.AlertMessage) (*int, error) {
	cfg, err := parseConfig(rawConfig)
	if err != nil {
		return nil, err
	}

	secret, err := parseSecret(rawSecret)
	if err != nil {
		return nil, err
	}

	body, err := encode(message, c.now())
	if err != nil {
		return nil, err
	}

	limited, cancel := context.WithTimeout(ctx, cfg.timeout())
	defer cancel()

	request, err := http.NewRequestWithContext(limited, http.MethodPost, secret.URL, bytes.NewReader(body))
	if err != nil {
		return nil, domain.Invalid("the address of the webhook is not valid")
	}

	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set(eventHeader, string(message.Event))

	if secret.SigningSecret != "" {
		request.Header.Set(signatureHeader, sign(body, secret.SigningSecret))
	}

	transport := c.strict
	if cfg.AllowInsecureTLS {
		transport = c.lenient
	}

	start := time.Now()

	response, err := transport.RoundTrip(request)
	if err != nil {
		return nil, unreachable(ctx, err, secret)
	}
	defer func() { _ = response.Body.Close() }()

	latency := rest.Milliseconds(start)

	// Nobody needs the answer, but a connection can be used again only once it was read.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxAnswer))

	return latency, verdict(response, c.now())
}

func sign(body []byte, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(body)

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// verdict says what an answer means. Only what may pass by itself is an error that is tried again.
func verdict(response *http.Response, now time.Time) error {
	code := response.StatusCode

	switch {
	case code >= http.StatusOK && code < http.StatusMultipleChoices:
		return nil
	case code >= http.StatusMultipleChoices && code < http.StatusBadRequest:
		return domain.Invalid("the webhook answered %d and leads elsewhere, enter the address it leads to", code)
	case code == http.StatusTooManyRequests:
		if wait := retryAfter(response.Header.Get("Retry-After"), now); wait > 0 {
			return &domain.RateLimitError{RetryAfter: wait}
		}
	case code >= http.StatusBadRequest && code < http.StatusInternalServerError && code != http.StatusRequestTimeout:
		return domain.Invalid("the webhook answered %d", code)
	}

	return fmt.Errorf("the webhook answered %d", code)
}

// retryAfter reads a number of seconds or a date. It returns 0 for anything else.
func retryAfter(header string, now time.Time) time.Duration {
	if number, err := strconv.ParseUint(header, 10, 31); err == nil {
		return min(time.Duration(number)*time.Second, maxRetryAfter)
	}

	at, err := http.ParseTime(header)
	if err != nil {
		return 0
	}

	return max(0, min(at.Sub(now), maxRetryAfter))
}

// unreachable says why there was no answer. The errors of the network name the address, and those about
// an answer that makes no sense quote it, maybe with a piece of a credential that nothing recognises
// any more. So little of them is passed on.
func unreachable(ctx context.Context, err error, secret secret) error {
	if ended := ctx.Err(); ended != nil {
		return fmt.Errorf("the webhook was not reached: %w", ended)
	}

	var (
		certificate *tls.CertificateVerificationError
		record      tls.RecordHeaderError
		lookup      *net.DNSError
		operation   *net.OpError
		failure     net.Error
	)

	switch {
	case errors.As(err, &certificate):
		// Its reason lists the names that the certificate is for.
		return fmt.Errorf("the webhook was not reached: %w", rest.ErrCertificate)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &failure) && failure.Timeout():
		return errors.New("the webhook did not answer in time")
	case errors.As(err, &lookup):
		return errors.New("the webhook was not reached: its name could not be looked up")
	case errors.As(err, &record):
		return errors.New("the webhook was not reached: it does not speak TLS")
	case errors.As(err, &operation) && operation.Err != nil:
		return fmt.Errorf("the webhook was not reached: %s", domain.CleanReason(secret.scrub(cause(operation).Error())))
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("the webhook was not reached: it hung up without an answer")
	default:
		return errors.New("the webhook was not reached: there was no answer that makes sense")
	}
}

// cause is what went wrong, without where. With a proxy, one such error is within another.
func cause(operation *net.OpError) error {
	var inner *net.OpError
	for errors.As(operation.Err, &inner) && inner.Err != nil {
		operation = inner
	}

	return operation.Err
}
