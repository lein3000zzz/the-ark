package mailer

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging/slogging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/messages"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// fakeServer is an SMTP server: PLAIN sign-in, STARTTLS when it has a certificate, TLS from
// the start when implicit, and refusing whom it is told to.
type fakeServer struct {
	addr     string
	cert     *tls.Certificate
	implicit bool
	user     string
	pass     string
	refuse   string // a recipient answered 550
	hangUp   bool   // closes the connection once it has the message

	mu       sync.Mutex
	received []string
	upgraded bool
}

func (f *fakeServer) start(t *testing.T) {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	if f.implicit {
		listener = tls.NewListener(listener, f.tlsConfig())
	}

	f.addr = listener.Addr().String()

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			go f.serve(t.Context(), conn)
		}
	}()
}

func (f *fakeServer) tlsConfig() *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{*f.cert}, MinVersion: tls.VersionTLS12}
}

func (f *fakeServer) serve(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReader(conn)
	say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	secure := f.implicit

	say("220 fake ESMTP")

	for {
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}

		command := strings.TrimSpace(line)
		upper := strings.ToUpper(command)

		switch {
		case strings.HasPrefix(upper, "EHLO"):
			say("250-fake")

			if f.cert != nil && !secure {
				say("250-STARTTLS")
			}

			say("250 AUTH PLAIN")
		case upper == "STARTTLS":
			say("220 go ahead")

			upgraded := tls.Server(conn, f.tlsConfig())
			if err := upgraded.HandshakeContext(ctx); err != nil {
				return
			}

			conn, reader, secure = upgraded, bufio.NewReader(upgraded), true

			f.mu.Lock()
			f.upgraded = true
			f.mu.Unlock()
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(command[len("AUTH PLAIN"):]))
			parts := strings.Split(string(raw), "\x00")

			if len(parts) == 3 && parts[1] == f.user && parts[2] == f.pass {
				say("235 2.7.0 Authentication successful")
			} else {
				say("535 5.7.8 Authentication credentials invalid: " + parts[len(parts)-1])
			}
		case strings.HasPrefix(upper, "RCPT TO") && f.refuse != "" && strings.Contains(command, f.refuse):
			say("550 5.1.1 No such user here")
		case upper == "DATA":
			say("354 End data with <CR><LF>.<CR><LF>")

			message, err := readMessage(reader)
			if err != nil {
				return
			}

			f.mu.Lock()
			f.received = append(f.received, message)
			f.mu.Unlock()

			say("250 2.0.0 Ok: queued")

			if f.hangUp {
				return
			}
		case upper == "QUIT":
			say("221 2.0.0 Bye")

			return
		default:
			say("250 2.0.0 Ok")
		}
	}
}

func readMessage(reader *bufio.Reader) (string, error) {
	var message strings.Builder

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}

		if line == ".\r\n" {
			return message.String(), nil
		}

		message.WriteString(line)
	}
}

func (f *fakeServer) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.received...)
}

// selfSigned is a certificate for 127.0.0.1, and a pool that trusts it.
func selfSigned(t *testing.T) (*tls.Certificate, *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fake"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(leaf)

	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

type source struct {
	server domain.MailServer
	err    error
}

func (s source) MailServer(context.Context) (domain.MailServer, error) { return s.server, s.err }

func mailerFor(
	t *testing.T, f *fakeServer, security domain.MailSecurity, trust *x509.CertPool, user, password string,
) *SMTP {
	t.Helper()

	host, rawPort, err := net.SplitHostPort(f.addr)
	require.NoError(t, err)

	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)

	mailer := New(source{server: domain.MailServer{
		MailSettings: domain.MailSettings{
			Host: host, Port: port, Security: security, Username: user,
			FromAddress: "ark@example.com", FromName: "The Ark",
		},
		Password: password,
	}}, logging.Noop())
	mailer.rootCAs, mailer.timeout = trust, 5*time.Second

	return mailer
}

var hello = ports.Mail{To: "ada@example.com", Subject: "Hello", Text: "Plain words.", HTML: "<p>HTML words.</p>"}

func TestSendPlain(t *testing.T) {
	t.Parallel()

	server := &fakeServer{}
	server.start(t)

	require.NoError(t, mailerFor(t, server, domain.MailPlain, nil, "", "").Send(t.Context(), hello))

	received := server.messages()
	require.Len(t, received, 1)
	assert.Contains(t, received[0], `From: "The Ark" <ark@example.com>`)
	assert.Contains(t, received[0], "To: <ada@example.com>")
	assert.Contains(t, received[0], "Subject: Hello")
	assert.Contains(t, received[0], "multipart/alternative")
	assert.Contains(t, received[0], "Plain words.")
	assert.Contains(t, received[0], "text/html")
	assert.Contains(t, received[0], "Auto-Submitted: auto-generated")
	assert.Regexp(t, `Message-ID: <[0-9a-f]{32}@example\.com>`, received[0], "on the From domain, naming no machine")
}

func TestSendSignsIn(t *testing.T) {
	t.Parallel()

	server := &fakeServer{user: "ark", pass: "s3cret"}
	server.start(t)

	// To this very machine, a plain connection may carry the password.
	require.NoError(t, mailerFor(t, server, domain.MailPlain, nil, "ark", "s3cret").Send(t.Context(), hello))
	assert.Len(t, server.messages(), 1)

	err := mailerFor(t, server, domain.MailPlain, nil, "ark", "mistaken").Send(t.Context(), hello)
	require.ErrorIs(t, err, domain.ErrMailFailed)
	assert.Contains(t, err.Error(), "535", "what the server answered")
	assert.NotContains(t, err.Error(), "mistaken", "not even if the server repeats the password")
}

func TestSendRefused(t *testing.T) {
	t.Parallel()

	server := &fakeServer{refuse: "nobody@example.com"}
	server.start(t)

	message := hello
	message.To = "nobody@example.com"

	err := mailerFor(t, server, domain.MailPlain, nil, "", "").Send(t.Context(), message)
	require.ErrorIs(t, err, domain.ErrMailFailed)
	assert.Contains(t, err.Error(), "No such user here")
}

func TestSendSTARTTLS(t *testing.T) {
	t.Parallel()

	cert, pool := selfSigned(t)
	server := &fakeServer{cert: cert, user: "ark", pass: "s3cret"}
	server.start(t)

	err := mailerFor(t, server, domain.MailSTARTTLS, nil, "ark", "s3cret").Send(t.Context(), hello)
	require.ErrorIs(t, err, domain.ErrMailFailed, "an untrusted certificate is refused")
	assert.Contains(t, err.Error(), "certificate")
	assert.Empty(t, server.messages())

	require.NoError(t, mailerFor(t, server, domain.MailSTARTTLS, pool, "ark", "s3cret").Send(t.Context(), hello))
	assert.Len(t, server.messages(), 1)
	assert.True(t, server.upgraded)
}

func TestSTARTTLSIsRequired(t *testing.T) {
	t.Parallel()

	server := &fakeServer{} // offers no STARTTLS
	server.start(t)

	err := mailerFor(t, server, domain.MailSTARTTLS, nil, "", "").Send(t.Context(), hello)
	require.ErrorIs(t, err, domain.ErrMailFailed)
	assert.Empty(t, server.messages(), "nothing goes in the clear")
}

func TestSendTLS(t *testing.T) {
	t.Parallel()

	cert, pool := selfSigned(t)
	server := &fakeServer{cert: cert, implicit: true}
	server.start(t)

	err := mailerFor(t, server, domain.MailTLS, nil, "", "").Send(t.Context(), hello)
	require.ErrorIs(t, err, domain.ErrMailFailed, "an untrusted certificate is refused")

	require.NoError(t, mailerFor(t, server, domain.MailTLS, pool, "", "").Send(t.Context(), hello))
	assert.Len(t, server.messages(), 1)
}

func TestSilentServerDoesNotHoldTheCaller(t *testing.T) {
	t.Parallel()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	for _, security := range []domain.MailSecurity{domain.MailSTARTTLS, domain.MailTLS, domain.MailPlain} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()

		start := time.Now()
		err := mailerFor(t, &fakeServer{addr: listener.Addr().String()}, security, nil, "", "").Send(ctx, hello)
		require.ErrorIs(t, err, domain.ErrMailFailed)
		assert.Less(t, time.Since(start), 3*time.Second, "%s", security)
	}
}

func TestDeliveredEvenIfTheServerHangsUp(t *testing.T) {
	t.Parallel()

	server := &fakeServer{hangUp: true}
	server.start(t)

	require.NoError(t, mailerFor(t, server, domain.MailPlain, nil, "", "").Send(t.Context(), hello))
	assert.Len(t, server.messages(), 1)
}

func TestSetUp(t *testing.T) {
	t.Parallel()

	broken := errors.New("no database")
	tests := map[string]struct {
		source  source
		ready   bool
		err     error
		sendErr error
	}{
		"nothing saved":       {source: source{err: domain.ErrMailNotSetUp}, sendErr: domain.ErrMailNotSetUp},
		"unreadable password": {source: source{err: domain.ErrMailPasswordUnreadable}, ready: true, sendErr: domain.ErrMailFailed},
		"no database":         {source: source{err: broken}, err: broken, sendErr: broken},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mailer := New(test.source, logging.Noop())

			ready, err := mailer.SetUp(t.Context())
			require.ErrorIs(t, err, test.err)
			assert.Equal(t, test.ready, ready)
			require.ErrorIs(t, mailer.Send(t.Context(), hello), test.sendErr)
		})
	}
}

func TestSendToNoAddress(t *testing.T) {
	t.Parallel()

	server := &fakeServer{}
	server.start(t)

	message := hello
	message.To = "not an address"

	var invalid *domain.InvalidError
	require.ErrorAs(t, mailerFor(t, server, domain.MailPlain, nil, "", "").Send(t.Context(), message), &invalid)
}

func TestLogsHoldNoSecrets(t *testing.T) {
	t.Parallel()

	const password, code = "s3cret-password", "493817"

	server := &fakeServer{user: "ark", pass: password}
	server.start(t)

	message, err := messages.LoginCode("ada@example.com", code, 10*time.Minute)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "log")

	logger, err := slogging.NewSlogLoggerWithConfig(slogging.Config{
		Level: logging.LevelTrace, Format: logging.FormatJSON, FilePath: path,
	})
	require.NoError(t, err)

	good := mailerFor(t, server, domain.MailPlain, nil, "ark", password)
	good.log = logger
	require.NoError(t, good.Send(t.Context(), message))

	refused := mailerFor(t, server, domain.MailPlain, nil, "somebody", password)
	refused.log = logger
	require.Error(t, refused.Send(t.Context(), message))
	require.NoError(t, logger.Close())

	logged, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(logged), "mail sent")
	assert.Contains(t, string(logged), "mail not sent")
	assert.NotContains(t, string(logged), password)
	assert.NotContains(t, string(logged), code)
	assert.Contains(t, server.messages()[0], code, "the code is in the mail itself")
}
