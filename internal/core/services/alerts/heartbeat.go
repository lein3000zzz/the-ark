package alerts

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	pingTimeout   = 10 * time.Second
	healthTimeout = 3 * time.Second
	maxPingAnswer = 16 * 1024
	// idlePulse is how often to look whether there is anything to do while the heartbeat is off.
	idlePulse = 5 * time.Minute
	// sickPulse is how soon to look again when The Ark was not well.
	sickPulse = 15 * time.Second

	userAgent = "the-ark"
)

func newPingClient() *http.Client {
	return &http.Client{
		Timeout: pingTimeout,
		// The address is a credential, and is only for whoever it was entered for.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// pingRegularly tells another service that The Ark is alive, for as long as it is. That service raises
// the alarm when it hears nothing, which The Ark itself could not do.
func (s *Service) pingRegularly(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()

	var last time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.pulse:
		case <-timer.C:
		}

		timer.Reset(s.beat(ctx, &last))
	}
}

// beat sends a heartbeat if one is due, and returns when to come back.
func (s *Service) beat(ctx context.Context, last *time.Time) time.Duration {
	record, err := readSettings(ctx, s.store.Setting)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error(ctx, "cannot tell whether to send a heartbeat", logging.Err(err))
		}

		return sickPulse
	}

	if !record.HeartbeatEnabled || record.HeartbeatURL == "" {
		return idlePulse
	}

	interval := time.Duration(record.HeartbeatIntervalSec) * time.Second
	if wait := interval - s.now().Sub(*last); wait > 0 && wait <= interval {
		return wait
	}

	// Silence is the message then.
	if err := s.wellEnough(ctx); err != nil {
		if ctx.Err() == nil {
			s.log.Error(ctx, "no heartbeat is sent", logging.Err(err))
			s.noteBeat(ctx, err)
		}

		return sickPulse
	}

	*last = s.now()

	if err := s.ping(ctx, record); err != nil && ctx.Err() == nil {
		s.log.Warn(ctx, "cannot send a heartbeat", logging.Err(err))
	}

	return interval
}

// wellEnough says why The Ark is not alive in a way that is of use to anyone.
func (s *Service) wellEnough(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()

	if err := s.db.Ping(ctx); err != nil {
		// The cause names hosts and users.
		return errors.New("the database does not answer")
	}

	if !s.beating() {
		return errors.New("nothing is being polled")
	}

	return nil
}

// ping calls the address and notes how that went.
func (s *Service) ping(ctx context.Context, record settingsRecord) error {
	err := s.call(ctx, record)
	if ctx.Err() == nil {
		s.noteBeat(ctx, err)
	}

	return err
}

func (s *Service) call(ctx context.Context, record settingsRecord) error {
	address, err := s.vault.Open(record.HeartbeatURL, urlContext)
	if err != nil {
		return domain.Invalid("the saved address of the heartbeat cannot be read, enter it again")
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return domain.Invalid("the address of the heartbeat is not valid")
	}

	request.Header.Set("User-Agent", userAgent)

	response, err := s.client.Do(request)
	if err != nil {
		return whyNot(err)
	}
	defer func() { _ = response.Body.Close() }()

	_, _ = io.CopyN(io.Discard, response.Body, maxPingAnswer)

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("it answered %d %s", response.StatusCode, http.StatusText(response.StatusCode))
	}

	return nil
}

// whyNot says why there was no answer in words of its own. What the library says may name the host, or
// quote an answer that has a part of the address in it, and nobody is to see any of that again.
func whyNot(err error) error {
	var (
		timeout     net.Error
		name        *net.DNSError
		certificate *tls.CertificateVerificationError
		code        syscall.Errno
	)

	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("no answer in time")
	case errors.As(err, &name):
		return errors.New("its name cannot be found")
	case errors.As(err, &certificate):
		return errors.New("its certificate is not trusted")
	case errors.As(err, &code):
		return errors.New(code.Error())
	default:
		return errors.New("it did not answer in a way that makes sense")
	}
}

func (s *Service) noteBeat(ctx context.Context, cause error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()

	var record beatRecord

	err := readInto(ctx, s.store.Setting, beatKey, &record)
	if err == nil {
		if record.LastError = ""; cause != nil {
			record.LastError = domain.CleanReason(cause.Error())
		} else {
			now := s.now().UTC()
			record.LastPingAt = &now
		}

		err = write(ctx, s.store, beatKey, record)
	}

	if err != nil {
		s.log.Warn(ctx, "cannot note how a heartbeat went", logging.Err(err))
	}
}

// TestHeartbeat calls the saved address now. failure says why that did not work.
func (s *Service) TestHeartbeat(ctx context.Context) (failure, err error) {
	record, err := readSettings(ctx, s.store.Setting)
	if err != nil {
		return nil, err
	}

	if record.HeartbeatURL == "" {
		return nil, domain.Invalid("save an address to call first")
	}

	if failure := s.ping(ctx, record); failure != nil {
		return failure, nil
	}

	return nil, nil
}
