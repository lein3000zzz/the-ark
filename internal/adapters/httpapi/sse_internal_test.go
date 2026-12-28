package httpapi

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testTimeout = 10 * time.Second

type openStream struct {
	response *http.Response
	body     *bufio.Reader
	events   chan Event
	served   chan error
	cancel   context.CancelFunc
}

// startStream serves streams over a real connection, with server timeouts shorter than
// the stream lives.
func startStream(t *testing.T, streams *EventStreams) *openStream {
	t.Helper()

	stream := &openStream{events: make(chan Event), served: make(chan error, 1)}

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stream.served <- streams.Serve(&statusRecorder{ResponseWriter: w}, r, stream.events)
	}))
	server.Config.ReadTimeout = 100 * time.Millisecond
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	t.Cleanup(cancel)
	stream.cancel = cancel

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, http.NoBody)
	require.NoError(t, err)

	response, err := server.Client().Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })

	stream.response = response
	stream.body = bufio.NewReader(response.Body)

	return stream
}

func (s *openStream) next(t *testing.T) string {
	t.Helper()

	var block string

	for {
		line, err := s.body.ReadString('\n')
		require.NoError(t, err)

		if line == "\n" {
			return block
		}

		block += line
	}
}

func (s *openStream) requireServed(t *testing.T) {
	t.Helper()

	select {
	case err := <-s.served:
		require.NoError(t, err)
	case <-time.After(testTimeout):
		t.Fatal("the stream did not end")
	}
}

func TestEventStreamHeaders(t *testing.T) {
	t.Parallel()

	stream := startStream(t, NewEventStreams())

	assert.Equal(t, http.StatusOK, stream.response.StatusCode)
	assert.Equal(t, "text/event-stream", stream.response.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache, no-transform", stream.response.Header.Get("Cache-Control"))
	assert.Equal(t, "no", stream.response.Header.Get("X-Accel-Buffering"))
	assert.Equal(t, 20*time.Second, NewEventStreams().heartbeat)
}

func TestEventStreamOutlivesServerTimeouts(t *testing.T) {
	t.Parallel()

	streams := NewEventStreams()
	streams.heartbeat = 50 * time.Millisecond
	stream := startStream(t, streams)

	for range 8 {
		assert.Equal(t, ": ping\n", stream.next(t))
	}

	stream.events <- Event{ID: "7", Name: "node", Data: []byte("one\r\ntwo\rid: 9")}

	block := stream.next(t)
	for block == ": ping\n" {
		block = stream.next(t)
	}

	assert.Equal(t, "id: 7\nevent: node\ndata: one\ndata: two\ndata: id: 9\n", block)

	close(stream.events)
	stream.requireServed(t)
}

func TestEventStreamEndsWithClient(t *testing.T) {
	t.Parallel()

	stream := startStream(t, NewEventStreams())
	stream.next(t)
	stream.cancel()
	stream.requireServed(t)
}

func TestEventStreamEndsWithServer(t *testing.T) {
	t.Parallel()

	streams := NewEventStreams()
	stream := startStream(t, streams)
	stream.next(t)
	streams.Close()
	stream.requireServed(t)

	_, err := io.ReadAll(stream.body)
	require.NoError(t, err)
}

func TestEventRejectsFieldInjection(t *testing.T) {
	t.Parallel()

	for _, event := range []Event{{ID: "1\ndata: x"}, {Name: "a\rdata: x"}, {ID: "\x00"}} {
		_, err := event.encode()
		require.ErrorIs(t, err, errStreamField)
	}
}
