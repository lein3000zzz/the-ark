package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// heartbeatInterval is well under the 100 seconds Cloudflare waits for a silent origin.
	heartbeatInterval = 20 * time.Second
	// streamWriteTimeout is how long a client may take to accept one write.
	streamWriteTimeout = 10 * time.Second
)

var (
	errStreamField = errors.New("event id and name must be a single line")

	heartbeat = []byte(": ping\n\n")
)

// Event is one server-sent event. Data may have several lines; ID and Name may not.
type Event struct {
	ID   string
	Name string
	Data []byte
}

// EventStreams serves server-sent events. Closing it ends every open stream, which a
// graceful shutdown needs, as a stream never ends by itself.
type EventStreams struct {
	closing   context.Context
	Close     context.CancelFunc
	heartbeat time.Duration
}

// NewEventStreams returns streams that stay open until Close is called.
func NewEventStreams() *EventStreams {
	closing, stop := context.WithCancel(context.Background())

	return &EventStreams{closing: closing, Close: stop, heartbeat: heartbeatInterval}
}

// Serve sends events until the channel is closed, the client leaves or the server stops,
// with a heartbeat in between. All of those are a normal end and return nil.
func (s *EventStreams) Serve(w http.ResponseWriter, r *http.Request, events <-chan Event) error {
	controller := http.NewResponseController(w)

	// The server's own timeouts are for ordinary responses. Each write below gets its own.
	if err := controller.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("clear read deadline: %w", err)
	}

	setStreamHeaders(w.Header())
	w.WriteHeader(http.StatusOK)

	// Nothing that is written goes out in answer to a HEAD, so no write would ever fail. It would
	// go on for good, and hold a connection that the proxy in front takes for a free one.
	if r.Method == http.MethodHead {
		return nil
	}

	send := func(chunk []byte) error {
		deadline := time.Now().Add(streamWriteTimeout)
		if err := controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return fmt.Errorf("set write deadline: %w", err)
		}

		if _, err := w.Write(chunk); err != nil {
			return fmt.Errorf("write event: %w", err)
		}

		if err := controller.Flush(); err != nil {
			return fmt.Errorf("flush event: %w", err)
		}

		return nil
	}

	// The first heartbeat goes out at once, so that every proxy on the way passes on the
	// headers and the browser reports the stream as open.
	if err := send(heartbeat); err != nil {
		return ignoreGone(r, err)
	}

	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()

	for {
		var chunk []byte

		select {
		case <-r.Context().Done():
			return nil
		case <-s.closing.Done():
			return nil
		case <-ticker.C:
			chunk = heartbeat
		case event, open := <-events:
			if !open {
				return nil
			}

			encoded, err := event.encode()
			if err != nil {
				return err
			}

			chunk = encoded
		}

		if err := send(chunk); err != nil {
			return ignoreGone(r, err)
		}
	}
}

func setStreamHeaders(header http.Header) {
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("X-Accel-Buffering", "no")
	header.Del("Content-Length")
}

// ignoreGone drops the error of a write to a client that has left.
func ignoreGone(r *http.Request, err error) error {
	if r.Context().Err() == nil {
		return err
	}

	return nil
}

func (e Event) encode() ([]byte, error) {
	if strings.ContainsAny(e.ID, "\r\n\x00") || strings.ContainsAny(e.Name, "\r\n") {
		return nil, errStreamField
	}

	var out bytes.Buffer

	if e.ID != "" {
		out.WriteString("id: " + e.ID + "\n")
	}

	if e.Name != "" {
		out.WriteString("event: " + e.Name + "\n")
	}

	// A carriage return ends a line too, so data left with one could begin a field.
	data := bytes.ReplaceAll(e.Data, []byte("\r\n"), []byte("\n"))
	data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))

	for line := range bytes.SplitSeq(data, []byte("\n")) {
		out.WriteString("data: ")
		out.Write(line)
		out.WriteByte('\n')
	}

	out.WriteByte('\n')

	return out.Bytes(), nil
}
