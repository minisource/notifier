package handlers

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/minisource/go-common/logging"
	"github.com/minisource/notifier/internal/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/valyala/fasthttp/fasthttputil"
)

// nopLogger implements logging.Logger without producing any output.
type nopLogger struct{}

func (nopLogger) Init()                                                                                              {}
func (nopLogger) Debug(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {}
func (nopLogger) Debugf(template string, args ...interface{})                                                       {}
func (nopLogger) Info(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{})  {}
func (nopLogger) Infof(template string, args ...interface{})                                                        {}
func (nopLogger) Warn(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{})  {}
func (nopLogger) Warnf(template string, args ...interface{})                                                        {}
func (nopLogger) Error(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {}
func (nopLogger) Errorf(template string, args ...interface{})                                                       {}
func (nopLogger) Fatal(cat logging.Category, sub logging.SubCategory, msg string, extra map[logging.ExtraKey]interface{}) {}
func (nopLogger) Fatalf(template string, args ...interface{})                                                       {}

// sseTestClient is a real client side of a pipe-connected Fiber server. The
// connection is owned by the test: closing it (t.Cleanup) terminates the
// server-side stream goroutine immediately, so no test can hang.
type sseTestClient struct {
	bus    *events.Bus
	body   *bufio.Reader
	closer *fasthttputil.PipeConns
}

func newSSETestClient(t *testing.T) *sseTestClient {
	t.Helper()

	bus := events.NewBus(nopLogger{})
	handler := &RealtimeHandler{
		bus:       bus,
		logger:    nopLogger{},
		heartbeat: 100 * time.Millisecond,
	}

	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Get("/v1/admin/events", handler.HandleSSE)

	pc := fasthttputil.NewPipeConns()
	server := &fasthttp.Server{Handler: app.Handler()}
	go func() { _ = server.ServeConn(pc.Conn1()) }()

	req := httptest.NewRequest(http.MethodGet, "/v1/admin/events", nil)

	// Write the request into the pipe first, then read the streaming response.
	require.NoError(t, req.Write(pc.Conn2()))
	resp, err := http.ReadResponse(bufio.NewReader(pc.Conn2()), req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))

	t.Cleanup(func() { _ = pc.Close() })

	return &sseTestClient{
		bus:    bus,
		body:   bufio.NewReader(resp.Body),
		closer: pc,
	}
}

// readFrame reads the next SSE frame (line by line until a blank line).
func (c *sseTestClient) readFrame(t *testing.T) string {
	t.Helper()

	var sb strings.Builder
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for SSE frame")
		default:
		}
		line, err := c.body.ReadString('\n')
		require.NoError(t, err)
		sb.WriteString(line)
		if strings.TrimSpace(line) == "" {
			return sb.String()
		}
	}
}

func TestRealtimeHandlerSSEStreamsEvents(t *testing.T) {
	client := newSSETestClient(t)

	// First frame: the "connected" comment.
	first := client.readFrame(t)
	assert.True(t, strings.HasPrefix(first, ": connected"), "expected comment frame, got %q", first)

	// Publish an event and expect a data frame.
	client.bus.Publish(events.TypeNotificationCreated, map[string]any{"id": "n1"})

	frame := client.readFrame(t)
	require.True(t, strings.HasPrefix(frame, "data: "), "expected data frame, got %q", frame)

	payload := strings.TrimSpace(strings.TrimPrefix(frame, "data: "))
	var ev events.Event
	require.NoError(t, json.Unmarshal([]byte(payload), &ev))
	assert.Equal(t, events.TypeNotificationCreated, ev.Type)

	data, ok := ev.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "n1", data["id"])
	assert.False(t, ev.Timestamp.IsZero())
}

func TestRealtimeHandlerSSEHeartbeatOnIdle(t *testing.T) {
	client := newSSETestClient(t)

	// Skip the connected comment, then the 100ms heartbeat must arrive
	// within the frame deadline (5s).
	_ = client.readFrame(t)
	frame := client.readFrame(t)
	assert.True(t, strings.HasPrefix(frame, ": ping"), "expected heartbeat comment, got %q", frame)
}

func TestRealtimeHandlerSSEToleratesDisconnect(t *testing.T) {
	client := newSSETestClient(t)
	_ = client.readFrame(t)

	// The handler holds one subscription (heartbeat 100ms). Before the
	// disconnect the bus must have exactly 1 subscriber.
	assert.Equal(t, 1, client.bus.Len())

	// Client disconnects mid-stream. Closing the pipe makes the next write /
	// flush fail, which must terminate the stream goroutine and release its
	// bus subscription — no leaked goroutine or subscriber.
	require.NoError(t, client.closer.Close())

	deadline := time.After(3 * time.Second)
	for client.bus.Len() > 0 {
		select {
		case <-deadline:
			t.Fatalf("handler subscription never released after disconnect (len=%d)", client.bus.Len())
		default:
			time.Sleep(20 * time.Millisecond)
		}
	}

	// After release, publishing must not panic.
	require.NotPanics(t, func() {
		client.bus.Publish(events.TypeQueueStats, map[string]any{"pending": 1})
	})
}
