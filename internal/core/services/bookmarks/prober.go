package bookmarks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// probeTimeout is under the server's own limit on a response.
	probeTimeout = 10 * time.Second
	maxRedirects = 5

	// How much of an answer is read, and for how long, so that the other side sees a request
	// that was completed.
	maxDrain     = 64 * 1024
	drainTimeout = time.Second

	userAgent = "the-ark-probe"
)

var errRedirects = fmt.Errorf("more than %d redirects", maxRedirects)

// Result is how one probe went.
type Result struct {
	Status domain.Status
	// LatencyMS is nil when there was no answer.
	LatencyMS *int
	// HTTPStatus is the code of the answer, or 0.
	HTTPStatus int
	// TLSExpiresAt is when the certificate of the service ends, or nil when it showed none.
	TLSExpiresAt *time.Time
	// Reason says why the status is not ok.
	Reason string
	// AssertionsPassed says whether the answer was as expected, or is nil when nothing is expected of it.
	AssertionsPassed *bool
	// AssertionError says what was not as expected.
	AssertionError string
}

// stayKey marks the context of a request whose first answer counts, also if it leads elsewhere.
type stayKey struct{}

// Prober finds out whether a service answers.
type Prober struct {
	strict  *http.Client
	lenient *http.Client
	dialer  *net.Dialer
	timeout time.Duration
	drain   time.Duration
}

// NewProber returns a Prober.
func NewProber() *Prober {
	dialer := &net.Dialer{Timeout: probeTimeout}

	client := func(config *tls.Config) *http.Client {
		return &http.Client{
			Transport: &http.Transport{
				DialContext:         dialer.DialContext,
				TLSClientConfig:     config,
				TLSHandshakeTimeout: probeTimeout,
				// Each probe connects anew, as whoever opens the page would.
				DisableKeepAlives: true,
				ForceAttemptHTTP2: true,
			},
			CheckRedirect: func(next *http.Request, via []*http.Request) error {
				if next.Context().Value(stayKey{}) != nil {
					return http.ErrUseLastResponse
				}

				if len(via) > maxRedirects {
					return errRedirects
				}

				return nil
			},
		}
	}

	return &Prober{
		strict: client(nil),
		//nolint:gosec // G402: for services with a certificate of their own, one bookmark at a time.
		lenient: client(&tls.Config{InsecureSkipVerify: true}),
		dialer:  dialer,
		timeout: probeTimeout,
		drain:   drainTimeout,
	}
}

// Probe looks whether a bookmark's service answers. A service that does not is a result, not
// an error.
func (p *Prober) Probe(ctx context.Context, bookmark domain.Bookmark) Result {
	address, err := bookmark.Probe.Address(bookmark.URL)
	if err != nil {
		return failed(err)
	}

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	if bookmark.Probe.Type == domain.ProbeTCP {
		return p.tcp(ctx, address)
	}

	return p.http(ctx, address, bookmark)
}

func (p *Prober) tcp(ctx context.Context, address string) Result {
	start := time.Now()

	conn, err := p.dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return failed(err)
	}

	latency := milliseconds(time.Since(start))

	_ = conn.Close()

	return Result{Status: domain.StatusOK, LatencyMS: &latency}
}

// firstCertificate remembers when the first certificate that a probe comes across ends: that of
// the service itself, rather than of where it redirects to.
type firstCertificate struct {
	mu   sync.Mutex
	ends *time.Time
}

func (c *firstCertificate) saw(state tls.ConnectionState, err error) {
	chain := state.PeerCertificates

	// One that is not accepted, such as because it has expired, is what there is to know most.
	var refused *tls.CertificateVerificationError
	if errors.As(err, &refused) {
		chain = refused.UnverifiedCertificates
	}

	c.note(chain)
}

func (c *firstCertificate) note(chain []*x509.Certificate) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.ends == nil && len(chain) > 0 {
		ends := chain[0].NotAfter.UTC()
		c.ends = &ends
	}
}

func (c *firstCertificate) expiry() *time.Time {
	// A connection that was given up may still be on its way.
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.ends
}

func (p *Prober) http(ctx context.Context, address string, bookmark domain.Bookmark) Result {
	if bookmark.ProbeAssertions.Stays() {
		ctx = context.WithValue(ctx, stayKey{}, true)
	}

	certificate := &firstCertificate{}
	result := p.get(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeDone: certificate.saw,
	}), address, bookmark.Probe.TLSSkipVerify, bookmark.ProbeAssertions)
	// Also when nothing came after the handshake.
	result.TLSExpiresAt = certificate.expiry()

	// Without a whole answer, it is not the expected one either.
	if !bookmark.ProbeAssertions.IsZero() {
		passed := result.Status == domain.StatusOK
		result.AssertionsPassed, result.AssertionError = &passed, result.Reason
	}

	return result
}

func (p *Prober) get(ctx context.Context, address string, skipVerify bool, want domain.ProbeAssertions) Result {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return failed(err)
	}

	request.Header.Set("User-Agent", userAgent)

	client := p.strict
	if skipVerify {
		client = p.lenient
	}

	start := time.Now()

	response, err := client.Do(request)
	if err != nil {
		return failed(err)
	}

	defer func() { _ = response.Body.Close() }()

	latency := milliseconds(time.Since(start))
	result := Result{Status: domain.StatusOK, LatencyMS: &latency, HTTPStatus: response.StatusCode}
	got := answer{status: response.StatusCode, latencyMS: latency, header: response.Header}

	if want.NeedsBody() {
		if got.body, got.tooLong, err = readBody(response.Body); err != nil {
			result.Status, result.Reason = domain.StatusError, brokeOff(err)

			return result
		}
	} else {
		// A page that never ends must not hold the probe up.
		stop := time.AfterFunc(p.drain, cancel)
		defer stop.Stop()

		_, _ = io.CopyN(io.Discard, response.Body, maxDrain)
	}

	failures := unexpected(got, want)
	if len(failures) == 0 {
		return result
	}

	result.Status, result.Reason = domain.StatusDegraded, domain.CleanReason(strings.Join(failures, "; "))

	if response.StatusCode >= http.StatusInternalServerError && !slices.Contains(want.ExpectedStatuses, response.StatusCode) {
		result.Status = domain.StatusError
	}

	return result
}

func failed(err error) Result {
	// Without the method and the address, which the bookmark has already.
	var outer *url.Error
	if errors.As(err, &outer) {
		err = outer.Err
	}

	reason := err.Error()
	if timedOut(err) {
		reason = "no answer in time"
	}

	return Result{Status: domain.StatusError, Reason: domain.CleanReason(reason)}
}

// brokeOff says why there was only a part of an answer.
func brokeOff(err error) string {
	if timedOut(err) {
		return "the answer did not end in time"
	}

	return domain.CleanReason("the answer broke off: " + err.Error())
}

func timedOut(err error) bool {
	var timeout net.Error

	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}

// milliseconds rounds up, as an answer always takes some time.
func milliseconds(took time.Duration) int {
	return int(math.Ceil(float64(took) / float64(time.Millisecond)))
}
