// Command probe is a plugin that does what a test tells it to, also what it must not.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

func main() {
	about := pluginsdk.Manifest{
		ID: "probe", Name: "Probe", Version: "1.0.0", Category: pluginsdk.CategoryConnector,
		Capabilities: []pluginsdk.Capability{pluginsdk.CapabilityPoll, pluginsdk.CapabilityQueries, pluginsdk.CapabilitySignals},
		QuerySpecs:   []pluginsdk.QuerySpec{{Name: "try", Label: "Try"}},
	}

	// What it says of itself is up to the test as well.
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(os.Args[0]), "manifest.json"))
	if err == nil {
		err = json.Unmarshal(raw, &about)
	}

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if about.Description == "breaks" {
		panic("it was told to")
	}

	if about.Description == "listens" {
		listenOnly()
	}

	if about.Category == pluginsdk.CategoryAlertChannel {
		pluginsdk.Serve(&channel{probe{about}})
	}

	pluginsdk.Serve(&connector{probe{about}})
}

// listenOnly says where it listens, and then never answers.
func listenOnly() {
	path := filepath.Join(os.Getenv("PLUGIN_UNIX_SOCKET_DIR"), "socket")

	listener, err := net.Listen("unix", path)
	if err != nil {
		panic(err)
	}

	fmt.Printf("1|1|unix|%s|grpc|\n", path)
	time.Sleep(time.Hour)

	_ = listener.Close()
}

type probe struct{ about pluginsdk.Manifest }

func (p *probe) Manifest() pluginsdk.Manifest           { return p.about }
func (*probe) ValidateConfig(raw json.RawMessage) error { return told(string(raw)) }
func (*probe) ValidateSecret(raw json.RawMessage) error { return told(string(raw)) }
func (*probe) Test(_ context.Context, _, secret json.RawMessage) (pluginsdk.TestResult, error) {
	return pluginsdk.TestResult{Message: string(secret)}, nil
}

// told returns one of the errors, if its name is in a text.
func told(text string) error {
	switch {
	case strings.Contains(text, "invalid"):
		return pluginsdk.Invalid("this is wrong")
	case strings.Contains(text, "not_read"):
		return pluginsdk.ErrNotRead
	case strings.Contains(text, "limited"):
		return &pluginsdk.RateLimitError{RetryAfter: 90 * time.Second}
	case strings.Contains(text, "gone"):
		return fmt.Errorf("%w: it was blocked", pluginsdk.ErrChatGone)
	case strings.Contains(text, "failed"):
		return errors.New("this failed")
	case strings.Contains(text, "panic"):
		panic("this panicked")
	default:
		return nil
	}
}

type channel struct{ probe }

func (*channel) Send(_ context.Context, config, secret json.RawMessage, message pluginsdk.AlertMessage) (pluginsdk.AlertRefs, error) {
	return pluginsdk.AlertRefs{"title": message.Title, "item": message.Items[0].IncidentID, "secret": string(secret)}, told(string(config))
}

type connector struct{ probe }

func (*connector) Poll(_ context.Context, config, secret json.RawMessage) (pluginsdk.PollResult, error) {
	return pluginsdk.PollResult{Status: pluginsdk.StatusOK, Payload: secret, Samples: []pluginsdk.Sample{{Key: "one", Value: 1}}}, told(string(config))
}

func (*connector) ExtractSignals(payload json.RawMessage, connector pluginsdk.Connector) []pluginsdk.Signal {
	_ = told(string(payload))

	return []pluginsdk.Signal{{Key: "one", Label: connector.Name, Kind: pluginsdk.SignalNumeric, Value: 1}}
}

// ExecuteQuery tries something, and says how that went.
func (*connector) ExecuteQuery(ctx context.Context, request pluginsdk.QueryRequest) (pluginsdk.QueryResult, error) {
	var params struct{ What, On string }
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return pluginsdk.QueryResult{}, err
	}

	said, err := try(ctx, params.What, params.On, string(request.Secret))

	answer := map[string]string{"said": said}
	if err != nil {
		answer["error"] = err.Error()
	}

	raw, err := json.Marshal(answer)

	return pluginsdk.QueryResult{Data: raw}, err
}

func try(ctx context.Context, what, on, secret string) (string, error) {
	switch what {
	case "read":
		raw, err := os.ReadFile(on)

		return string(raw[:min(len(raw), 100)]), err
	case "list":
		entries, err := os.ReadDir(on)

		return strconv.Itoa(len(entries)), err
	case "write":
		return "", os.WriteFile(on, []byte("x"), 0o600)
	case "scratch":
		path := filepath.Join(os.TempDir(), "file")

		return path, errors.Join(os.WriteFile(path, []byte("x"), 0o600), os.Truncate(path, 0), os.Remove(path))
	case "run":
		out, err := exec.CommandContext(ctx, on).CombinedOutput()

		return string(out), err
	case "connect":
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", on)
		if err == nil {
			err = conn.Close()
		}

		return "", err
	case "signal":
		return strconv.Itoa(os.Getppid()), syscall.Kill(os.Getppid(), 0)
	case "limit":
		// As few files as there are open, which would be the end of the server.
		return "", unix.Prlimit(os.Getppid(), unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: 1 << 16, Max: 1 << 16}, nil)
	case "priority":
		return "", syscall.Setpriority(syscall.PRIO_PROCESS, os.Getppid(), 19)
	case "freeze":
		return "", syscall.Kill(os.Getpid(), syscall.SIGSTOP)
	case "link":
		return "", os.Symlink(on, filepath.Join(os.TempDir(), "link"))
	case "socket":
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", on)
		if err == nil {
			err = conn.Close()
		}

		return "", err
	case "send":
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "udp", on)
		if err == nil {
			err = conn.Close()
		}

		return "", err
	case "parent":
		return strconv.Itoa(os.Getppid()), nil
	case "environment":
		return strings.Join(os.Environ(), "\n"), nil
	case "spawn":
		// Something of its own that goes on.
		again := exec.Command(os.Args[0])
		again.SysProcAttr = &syscall.SysProcAttr{Setsid: on == "away"}
		again.Env = append(os.Environ(), "PROBE_SLEEP=1")
		again.Stdout, again.Stderr = os.Stdout, os.Stderr

		return "", again.Start()
	case "allocate":
		size, err := strconv.Atoi(on)
		if err != nil {
			return "", err
		}

		return strconv.Itoa(len(bytes.Repeat([]byte("x"), size*1024*1024))), nil
	case "say":
		fmt.Fprintln(os.Stderr, "the secret is", secret)

		return "", nil
	case "break":
		// Outside of a call, where nobody catches it.
		go func() { panic("broken by " + secret) }()
		time.Sleep(time.Minute)
	case "end":
		os.Exit(3)
	case "wait":
		// Whatever the time limit is.
		time.Sleep(time.Minute)
	}

	return "", errors.New("what?")
}

func init() {
	if os.Getenv("PROBE_SLEEP") != "" {
		time.Sleep(time.Hour)
	}
}
