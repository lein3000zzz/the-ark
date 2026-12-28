package rest

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	userAgent = "the-ark"

	dialTimeout = 10 * time.Second
	// idleTimeout is longer than the usual time between two polls, which then share a connection.
	idleTimeout  = 90 * time.Second
	idlePerHost  = 4
	maxBody      = 16 * 1024 * 1024
	maxErrorBody = 64 * 1024

	hidden = "[hidden]"
)

// ErrCertificate means that the other side's certificate was not accepted.
var ErrCertificate = errors.New("its certificate is not trusted")

// StatusError is an answer other than 2xx.
type StatusError struct {
	Code int
	// Message is what the other side gave as the reason.
	Message string
	// Body is the start of the answer as it came. It may repeat credentials, so what is taken
	// from it has to go through Hide.
	Body []byte
}

func (e *StatusError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("answered %d %s", e.Code, e.Message))
}

// IsStatus says whether an error is an answer with this status.
func IsStatus(err error, code int) bool {
	var status *StatusError

	return errors.As(err, &status) && status.Code == code
}

// Client asks HTTP APIs, mostly for JSON.
type Client struct{ http *http.Client }

// NewClient returns a Client. A proxy, if there is one, carries all of its connections.
func NewClient(proxy *url.URL, skipVerify bool) *Client {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: dialTimeout}).DialContext,
		TLSHandshakeTimeout: dialTimeout,
		IdleConnTimeout:     idleTimeout,
		MaxIdleConnsPerHost: idlePerHost,
		ForceAttemptHTTP2:   true,
	}

	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}

	if skipVerify {
		//nolint:gosec // G402: for systems with a certificate of their own, one connector at a time.
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	return &Client{http: &http.Client{
		Transport: transport,
		// The credentials are for the address that was entered, not for where it points on to.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Clients has a Client for systems whose certificate is checked, and one for the others.
type Clients struct{ strict, lenient *Client }

// NewClients returns Clients. A proxy, if there is one, carries all of their connections.
func NewClients(proxy *url.URL) *Clients {
	return &Clients{strict: NewClient(proxy, false), lenient: NewClient(proxy, true)}
}

// For returns the Client for a system.
func (c *Clients) For(skipVerify bool) *Client {
	if skipVerify {
		return c.lenient
	}

	return c.strict
}

// Request is one question to an API.
type Request struct {
	Method string
	URL    string
	// Authorization is the header of that name.
	Authorization string
	// Secrets are what must not appear in an error, should the answer repeat it.
	Secrets []string
	// Form is sent as the body, if there is one.
	Form url.Values
	// JSON is sent as the body, if there is one and no Form.
	JSON any
	// Header is filled with the header of the answer, unless it is nil.
	Header http.Header
}

// body returns what to send, and of which type it is.
func (r Request) body() (body io.Reader, contentType string, err error) {
	switch {
	case r.Form != nil:
		return strings.NewReader(r.Form.Encode()), "application/x-www-form-urlencoded", nil
	case r.JSON != nil:
		raw, err := json.Marshal(r.JSON)
		if err != nil {
			return nil, "", fmt.Errorf("encode request: %w", err)
		}

		return bytes.NewReader(raw), "application/json", nil
	default:
		return http.NoBody, "", nil
	}
}

// Do sends a request and decodes the answer, unless into is nil.
func (c *Client) Do(ctx context.Context, request Request, into any) error {
	response, err := c.send(ctx, request, "application/json")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return fmt.Errorf("the answer broke off: %w", err)
	}

	if len(raw) > maxBody {
		return errors.New("it answered with too much")
	}

	if into == nil {
		return nil
	}

	if err := json.Unmarshal(raw, into); err != nil {
		// The error would quote the answer.
		return errors.New("it did not answer with the JSON that was expected: check the address")
	}

	return nil
}

// Text sends a request and returns the answer as it came, which is not JSON but a file. Of a longer
// one it returns the first limit bytes, and says so. Credentials are not taken out of it.
func (c *Client) Text(ctx context.Context, request Request, limit int64) (text string, cut bool, err error) {
	response, err := c.send(ctx, request, "*/*")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = response.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return "", false, fmt.Errorf("the answer broke off: %w", err)
	}

	if int64(len(raw)) > limit {
		return string(raw[:limit]), true, nil
	}

	return string(raw), false, nil
}

// send returns an answer that is 2xx, whose body the caller closes.
func (c *Client) send(ctx context.Context, request Request, accept string) (*http.Response, error) {
	body, contentType, err := request.body()
	if err != nil {
		return nil, err
	}

	outgoing, err := http.NewRequestWithContext(ctx, request.Method, request.URL, body)
	if err != nil {
		return nil, errors.New("the address is not valid")
	}

	outgoing.Header.Set("Accept", accept)
	outgoing.Header.Set("User-Agent", userAgent)

	if contentType != "" {
		outgoing.Header.Set("Content-Type", contentType)
	}

	if request.Authorization != "" {
		outgoing.Header.Set("Authorization", request.Authorization)
	}

	response, err := c.http.Do(outgoing)
	if err != nil {
		return nil, unreachable(err)
	}

	if request.Header != nil {
		maps.Copy(request.Header, response.Header)
	}

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		defer func() { _ = response.Body.Close() }()

		return nil, refusal(response, request.Secrets)
	}

	return response, nil
}

// unreachable leaves out the address, which everyone who sees the error knows.
func unreachable(err error) error {
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return fmt.Errorf("%w: %w", ErrCertificate, certificate.Err)
	}

	var failure *url.Error
	if errors.As(err, &failure) {
		return failure.Err
	}

	return err
}

func refusal(response *http.Response, secrets []string) error {
	status := &StatusError{Code: response.StatusCode}

	if response.StatusCode >= http.StatusMultipleChoices && response.StatusCode < http.StatusBadRequest {
		status.Message = "and leads elsewhere, enter the address it leads to"

		return status
	}

	// The reason is in the status line of some APIs, Proxmox among them.
	_, reason, _ := strings.Cut(response.Status, " ")
	status.Message = Hide(reason, secrets)

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	if err != nil {
		return status
	}

	status.Body = raw

	var body struct {
		Message string         `json:"message"`
		Error   any            `json:"error"`
		Errors  map[string]any `json:"errors"`
	}

	if json.Unmarshal(raw, &body) == nil {
		// Proxmox repeats the reason, with the end of the line.
		if message := strings.TrimSpace(body.Message); message != "" {
			status.Message = message
		} else if message, ok := body.Error.(string); ok && strings.TrimSpace(message) != "" {
			status.Message = strings.TrimSpace(message)
		}

		for field, problem := range body.Errors {
			status.Message += fmt.Sprintf("; %s: %v", field, problem)
		}
	}

	// Hidden before it is cut to size, which could leave half of a secret.
	status.Message = domain.CleanReason(Hide(status.Message, secrets))

	return status
}

// Hide takes the secrets out of a text. Some of them the core does not know of, such as a token
// that was given out for an hour, and it does not look into the payload of a snapshot.
func Hide(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, hidden)
		}
	}

	return text
}

// reserve is what WithTimeout leaves of the caller's time, to make something of the answers.
const reserve = time.Second

// WithTimeout is context.WithTimeout, but ends before the context it comes from does. What was read
// until then is still of use, which it is not once the caller has given up.
func WithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if end, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(end)-reserve)
	}

	return context.WithTimeout(ctx, timeout)
}

// Milliseconds is how long it has been since start, rounded up.
func Milliseconds(start time.Time) *int {
	latency := int(math.Ceil(float64(time.Since(start)) / float64(time.Millisecond)))

	return &latency
}
